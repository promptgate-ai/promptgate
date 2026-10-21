// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"log/slog"

	"github.com/promptgate-ai/promptgate/internal/event"
	mcpgateway "github.com/promptgate-ai/promptgate/internal/mcp/gateway"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// mountMCP serves the MCP gateway on surfaces.mcp_gateway.mount and
// keeps its servers in line with the config on every reload. The
// returned stop ends the sessions and the servers — local programs
// included — once the gateway has drained.
func mountMCP(srv *server.Server, snap *snapshot.Snapshot, log *slog.Logger, observe event.Observer) (stop func()) {
	set := servers.New(srv.Pool(), log)
	set.Apply(snap.Config.MCP)
	gw := mcpgateway.New(mcpgateway.Options{Snapshot: srv.Current, Servers: set, Log: log, Observe: observe})
	srv.Route(snap.Config.Surfaces.MCPGateway.Mount, gw)
	srv.OnReload(func(next *snapshot.Snapshot) { set.Apply(next.Config.MCP) })
	if len(snap.Config.MCP.Servers) > 0 && snap.Keys.Len() == 0 {
		log.Warn("the MCP gateway only accepts pg_ keys and none exists — create one with: promptgate keys create <name>")
	}
	return func() { gw.Close(); set.Close() }
}
