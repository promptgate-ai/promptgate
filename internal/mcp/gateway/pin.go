// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"net/http"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Pins keeps the definitions tools were pinned with; *store.PinStore.
type Pins interface {
	Pins(ctx context.Context, server string) ([]store.Pin, error)
	Trust(ctx context.Context, server, tool, hash string, def []byte, now time.Time) (bool, error)
	Change(ctx context.Context, server, tool, hash string, def []byte, now time.Time) (bool, error)
	Clear(ctx context.Context, server, tool string) error
}

// pinRefresh is how long the gateway trusts its copy of the pins: an
// accept from the CLI or the web UI applies within this time.
const pinRefresh = 2 * time.Second

// pinMembers are the parts of a tool definition a model reads or that
// decide what a call does; _meta, icons and the like don't count, so
// they can change without a false alarm.
var pinMembers = []string{"name", "title", "description", "inputSchema", "outputSchema", "annotations"}

// defHash is the sha256 of a tool definition's pinned members, in
// canonical JSON (RFC 8785): key order and spacing don't change it.
func defHash(def jsontext.Value) string {
	h := sha256.New()
	for _, m := range pinMembers {
		v := append(jsontext.Value(nil), member(def, m)...)
		if len(v) > 0 && v.Canonicalize() != nil {
			v = member(def, m)
		}
		h.Write([]byte(m))
		h.Write([]byte{0})
		h.Write(v)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

type pinKey struct{ server, tool string }

type pinState struct{ hash, pending string }

// pinCache is the gateway's copy of the pins, reloaded after pinRefresh.
type pinCache struct {
	mu     sync.RWMutex
	m      map[pinKey]pinState
	loaded time.Time
	now    func() time.Time
}

// changed checks a served definition against its pin: a tool seen for
// the first time is pinned as it is, the accepted definition passes
// (a change that went away is cleared), anything else is a change -
// recorded, reported once, and true.
func (g *Gateway) changed(ctx context.Context, srv servers.Server, tool, hash string, def jsontext.Value) bool {
	if g.opts.Pins == nil || srv.Config.PinMode() == config.PinOff {
		return false
	}
	g.pins.mu.Lock()
	defer g.pins.mu.Unlock()
	return g.changedLocked(ctx, srv, tool, hash, def)
}

// PinStore is where the gateway keeps its tool pins; nil when pinning
// is off.
func (g *Gateway) PinStore() Pins { return g.opts.Pins }

// withheld lists which of a server's tools are held back - their
// definition changed and the pin is on - checking all of them under one
// lock (lists of many servers are built in parallel). nil: none.
func (g *Gateway) withheld(ctx context.Context, srv servers.Server, items []servers.Item, checked []checkedItem) []bool {
	if g.opts.Pins == nil || srv.Config.PinMode() == config.PinOff {
		return nil
	}
	if g.pinsCurrent(srv.Name, items, checked) {
		return nil
	}
	on := srv.Config.PinMode() == config.PinOn
	held := make([]bool, len(items))
	g.pins.mu.Lock()
	defer g.pins.mu.Unlock()
	for i, it := range items {
		held[i] = g.changedLocked(ctx, srv, it.Name, checked[i].hash, it.Raw) && on
	}
	return held
}

// pinsCurrent reports, under the read lock, whether every listed tool
// matches its pin with nothing pending and the copy is fresh - the usual
// case, which then needs no write lock.
func (g *Gateway) pinsCurrent(server string, items []servers.Item, checked []checkedItem) bool {
	p := g.pins
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.m == nil || p.now().Sub(p.loaded) > pinRefresh {
		return false
	}
	for i, it := range items {
		if st, ok := p.m[pinKey{server, it.Name}]; !ok || st.hash != checked[i].hash || st.pending != "" {
			return false
		}
	}
	return true
}

// changedLocked is changed with g.pins.mu held.
func (g *Gateway) changedLocked(ctx context.Context, srv servers.Server, tool, hash string, def jsontext.Value) bool {
	st, p := g.opts.Pins, g.pins
	now := p.now()
	if p.m == nil || now.Sub(p.loaded) > pinRefresh {
		if all, err := st.Pins(ctx, ""); err == nil {
			p.m = make(map[pinKey]pinState, len(all))
			for _, x := range all {
				p.m[pinKey{x.Server, x.Tool}] = pinState{x.Hash, x.Pending}
			}
			p.loaded = now
		} else if p.m == nil {
			g.opts.Log.Warn("mcp pins unavailable", "err", err)
			return false
		}
	}
	k := pinKey{srv.Name, tool}
	cur, ok := p.m[k]
	switch {
	case !ok:
		if _, err := st.Trust(ctx, srv.Name, tool, hash, def, now); err == nil {
			p.m[k] = pinState{hash: hash}
		}
		return false
	case cur.hash == hash:
		if cur.pending != "" && st.Clear(ctx, srv.Name, tool) == nil {
			p.m[k] = pinState{hash: hash}
		}
		return false
	}
	if cur.pending != hash {
		news, err := st.Change(ctx, srv.Name, tool, hash, def, now)
		if err != nil {
			return true
		}
		p.m[k] = pinState{cur.hash, hash}
		if news {
			mode := srv.Config.PinMode()
			g.opts.Log.Warn("mcp tool definition changed since it was pinned", "server", srv.Name, "tool", tool, "pin", mode,
				"accept", "promptgate mcp accept "+srv.Name+"/"+tool)
			g.opts.Events.Publish(ops.MCPToolChanged, map[string]any{"server": srv.Name, "tool": tool, "pin": mode})
		}
	}
	return true
}

// checkPin refuses a call of a tool whose definition changed while the
// server's pin is on; nil lets it through. In "log" mode the change is
// recorded and reported, and the call goes on.
func (g *Gateway) checkPin(ctx context.Context, rq *req, c *call, srv servers.Server, tool, name string) *mcp.Message {
	if g.opts.Pins == nil || srv.Config.PinMode() == config.PinOff {
		return nil
	}
	items, _, err := g.lists.get(ctx, srv, servers.Tools, rq.snap.Config.MCP.ListTTL.Std())
	if err != nil {
		return nil
	}
	for _, it := range items {
		if it.Name != tool {
			continue
		}
		if g.changed(ctx, srv, tool, defHash(it.Raw), it.Raw) && srv.Config.PinMode() == config.PinOn {
			c.status, c.guard = http.StatusForbidden, "mcp: tool changed"
			return fail(codeAccessDenied, "%s changed its definition since it was approved and is held back until an admin accepts it: promptgate mcp accept %s/%s",
				name, srv.Name, tool)
		}
		return nil
	}
	return nil
}
