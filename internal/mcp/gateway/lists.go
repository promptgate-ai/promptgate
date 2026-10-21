// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// failedTTL keeps a failed list for a moment, so a dead server costs a
// timeout per few seconds rather than per request.
const failedTTL = 10 * time.Second

// metaUnavailable lists, in a merged list's _meta, the servers left out
// because they failed.
const metaUnavailable = "dev.promptgate/unavailable"

// lists caches each server's lists. Entries are keyed by connection: a
// server reopened on reload starts with an empty cache.
type lists struct {
	mu  sync.Mutex
	m   map[listKey]*listEntry
	now func() time.Time
}

type listKey struct {
	conn   upstream.Conn
	method string
}

type listEntry struct {
	done    chan struct{} // closed once loaded
	items   []servers.Item
	info    upstream.Info
	err     error
	expires time.Time
}

func newLists() *lists { return &lists{m: map[listKey]*listEntry{}, now: time.Now} }

// get returns a server's list, and what the server said about itself,
// from the cache or loads it once for all concurrent callers. A server
// without the list's capability has an empty one. ttl is list_ttl; a
// server's own shorter ttlMs wins. A cached list doesn't touch the
// server, so an idle-stopped program stays stopped.
func (l *lists) get(ctx context.Context, srv servers.Server, k servers.Kind, ttl time.Duration) ([]servers.Item, upstream.Info, error) {
	key := listKey{srv.Conn, k.Method}
	l.mu.Lock()
	e := l.m[key]
	if e != nil {
		select {
		case <-e.done:
			if l.now().Before(e.expires) {
				l.mu.Unlock()
				return e.items, e.info, e.err
			}
			e = nil
		default:
		}
	}
	if e == nil {
		e = &listEntry{done: make(chan struct{})}
		l.m[key] = e
		// The load outlives a caller that gives up, so the others waiting
		// for it still get the list; the connection's timeout bounds it.
		go l.load(context.WithoutCancel(ctx), e, srv, k, ttl)
	}
	l.mu.Unlock()
	select {
	case <-e.done:
		return e.items, e.info, e.err
	case <-ctx.Done():
		return nil, upstream.Info{}, ctx.Err()
	}
}

func (l *lists) load(ctx context.Context, e *listEntry, srv servers.Server, k servers.Kind, ttl time.Duration) {
	info, err := srv.Conn.Info(ctx)
	var items []servers.Item
	if err == nil && hasMember(info.Capabilities, k.Capability) {
		var own time.Duration
		items, own, err = servers.List(ctx, srv, k)
		if own > 0 && own < ttl {
			ttl = own
		}
	}
	if err != nil {
		ttl = failedTTL
	}
	l.mu.Lock()
	e.items, e.info, e.err, e.expires = items, info, err, l.now().Add(ttl)
	l.mu.Unlock()
	close(e.done)
}

// cached reports how many items a loaded, unexpired list holds, without
// loading it.
func (l *lists) cached(conn upstream.Conn, method string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.m[listKey{conn, method}]
	if e == nil {
		return 0, false
	}
	select {
	case <-e.done:
		return len(e.items), e.err == nil && l.now().Before(e.expires)
	default:
		return 0, false
	}
}

// prune forgets the lists of connections no longer in use.
func (l *lists) prune(live []servers.Server) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.m {
		if !slices.ContainsFunc(live, func(s servers.Server) bool { return s.Conn == key.conn }) {
			delete(l.m, key)
		}
	}
}

// list answers tools/list, prompts/list, resources/list and
// resources/templates/list with the merged lists of the servers the key
// may use. A failing server is left out and named in _meta. The merged
// list comes in one page.
func (g *Gateway) list(ctx context.Context, rq *req, c *call, m *mcp.Message, k servers.Kind) *mcp.Message {
	var p mcp.ListParams
	if len(m.Params) > 0 {
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return fail(mcp.CodeInvalidParams, "invalid params: %v", err)
		}
	}
	if p.Cursor != "" {
		return fail(mcp.CodeInvalidParams, "invalid params: unknown cursor")
	}
	all := g.opts.Servers.All()
	g.lists.prune(all)
	parts := make([][]jsontext.Value, len(all))
	errs := make([]error, len(all))
	var wg sync.WaitGroup
	for i, srv := range all {
		if k == servers.Tools && !rq.key.UsesMCPServer(srv.Name) || k != servers.Tools && !rq.key.AllowsMCPServer(srv.Name) {
			continue
		}
		wg.Go(func() { parts[i], errs[i] = g.serverList(ctx, rq, srv, k) })
	}
	wg.Wait()
	items := []jsontext.Value{}
	var down []string
	for i, err := range errs {
		if err != nil {
			g.opts.Log.Warn("mcp server left out of "+k.Method, "server", all[i].Name, "err", err)
			down = append(down, all[i].Name)
			continue
		}
		items = append(items, parts[i]...)
	}
	if k == servers.Tools {
		items = append(items, g.endpointTools(rq)...)
		items = append(items, g.controlTools(rq)...)
	}
	out := map[string]any{k.Field: items}
	if down != nil {
		out["_meta"] = map[string]any{metaUnavailable: down}
	}
	return result(out)
}

// serverList is one server's part of a merged list, renamed for agents.
func (g *Gateway) serverList(ctx context.Context, rq *req, srv servers.Server, k servers.Kind) ([]jsontext.Value, error) {
	items, info, err := g.lists.get(ctx, srv, k, rq.snap.Config.MCP.ListTTL.Std())
	if err != nil {
		return nil, err
	}
	sep := rq.snap.Config.MCP.Separator
	out := make([]jsontext.Value, 0, len(items))
	for _, it := range items {
		raw := it.Raw
		if k == servers.Tools {
			if !rq.key.AllowsMCPTool(srv.Name, it.Name) || !headersValid(srv, info, raw) {
				continue
			}
		}
		if k == servers.Tools || k == servers.Prompts {
			name, _ := json.Marshal(servers.Qualified(srv.Name, it.Name, sep))
			if raw, err = jsonsniff.Set(raw, "name", name); err != nil {
				continue
			}
		}
		out = append(out, raw)
	}
	return out, nil
}

// headersValid: a modern HTTP server's tool whose x-mcp-header
// annotations break the rules can't be called correctly, and clients
// must leave such tools out.
func headersValid(srv servers.Server, info upstream.Info, tool []byte) bool {
	if srv.Config.Stdio() || info.Era != mcp.EraModern || !bytes.Contains(tool, []byte("x-mcp-header")) {
		return true
	}
	_, err := mcp.ParamHeaders(member(tool, "inputSchema"))
	return err == nil
}

// member returns obj's raw member name, nil when absent.
func member(obj []byte, name string) jsontext.Value {
	var f [1]jsonsniff.Field
	if jsonsniff.FindInto(obj, f[:], name) != nil || !f[0].Found {
		return nil
	}
	return f[0].Raw(obj)
}

func hasMember(obj []byte, name string) bool { return len(obj) > 0 && member(obj, name) != nil }
