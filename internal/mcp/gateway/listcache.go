// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"slices"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/guard"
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
	// checked holds the items as agents get them — inspected by a guard
	// set (nil: none) and renamed with a separator — once per list, not
	// once per request.
	checked sync.Map // checkKey → []checkedItem
}

type checkKey struct {
	set *guard.Set
	sep string
}

// checkedItem is one definition after the guards.
type checkedItem struct {
	raw      jsontext.Value
	hash     string // of the definition as the server sent it (pin.go)
	blocked  bool
	findings []guard.Finding
}

func newLists() *lists { return &lists{m: map[listKey]*listEntry{}, now: time.Now} }

// get returns a server's list, and what the server said about itself,
// from the cache or loads it once for all concurrent callers. A server
// without the list's capability has an empty one. ttl is list_ttl; a
// server's own shorter ttlMs wins. A cached list doesn't touch the
// server, so an idle-stopped program stays stopped.
func (l *lists) get(ctx context.Context, srv servers.Server, k servers.Kind, ttl time.Duration) ([]servers.Item, upstream.Info, error) {
	e, err := l.entry(ctx, srv, k, ttl)
	if err != nil {
		return nil, upstream.Info{}, err
	}
	return e.items, e.info, e.err
}

// entry is get's cache entry, loaded.
func (l *lists) entry(ctx context.Context, srv servers.Server, k servers.Kind, ttl time.Duration) (*listEntry, error) {
	key := listKey{srv.Conn, k.Method}
	l.mu.Lock()
	e := l.m[key]
	if e != nil {
		select {
		case <-e.done:
			if l.now().Before(e.expires) {
				l.mu.Unlock()
				return e, nil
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
		return e, nil
	case <-ctx.Done():
		return nil, ctx.Err()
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
