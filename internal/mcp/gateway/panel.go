// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"errors"
	"sort"

	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

var errNoServer = errors.New("no such MCP server, or it is disabled")

// ServerStatus is one configured server, for status pages.
type ServerStatus struct {
	Name, Transport, Target string
	Disabled                bool
	State                   upstream.State
	// Tools is the number of tools in the list cache; -1 when the list
	// isn't loaded — reading the status never contacts a server.
	Tools int
}

// Status lists every configured server, disabled ones included.
func (g *Gateway) Status() []ServerStatus {
	cfg := g.opts.Snapshot().Config.MCP
	out := make([]ServerStatus, 0, len(cfg.Servers))
	for name, sc := range cfg.Servers {
		st := ServerStatus{Name: name, Disabled: sc.Disabled, Tools: -1}
		srv, ok := g.opts.Servers.Get(name)
		if !ok {
			srv = servers.Server{Name: name, Config: sc}
		} else {
			st.State = srv.Conn.State()
			if n, ok := g.lists.cached(srv.Conn, servers.Tools.Method); ok {
				st.Tools = n
			}
		}
		st.Transport, st.Target = srv.Transport(), srv.Target()
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ServerTools loads a server's tools, as agents get them before the
// renaming — it connects, or starts a local program.
func (g *Gateway) ServerTools(ctx context.Context, name string) ([]servers.Item, error) {
	srv, ok := g.opts.Servers.Get(name)
	if !ok {
		return nil, errNoServer
	}
	items, _, err := g.lists.get(ctx, srv, servers.Tools, g.opts.Snapshot().Config.MCP.ListTTL.Std())
	return items, err
}

// Restart reconnects a server; a local program stops and starts again
// on its next call. Its cached lists go with the old connection.
func (g *Gateway) Restart(name string) error {
	if !g.opts.Servers.Restart(name) {
		return errNoServer
	}
	g.lists.prune(g.opts.Servers.All())
	return nil
}
