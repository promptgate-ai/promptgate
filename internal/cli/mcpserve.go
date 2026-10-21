// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"log/slog"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/guard"
	mcpgateway "github.com/promptgate-ai/promptgate/internal/mcp/gateway"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/pipeline"
	"github.com/promptgate-ai/promptgate/internal/proxy"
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
	gw := mcpgateway.New(mcpgateway.Options{Snapshot: srv.Current, Servers: set, Log: log, Observe: observe,
		GuardLLM: guardLLM(srv.Pool()),
		// The plain handler: Wrap (metrics) comes later and counts the
		// agent's request already.
		Bridge: mcpgateway.HandlerBridge(srv.Handler(), snap.Config.Surfaces.AIGateway.Mount)})
	srv.Route(snap.Config.Surfaces.MCPGateway.Mount, gw)
	srv.OnReload(func(next *snapshot.Snapshot) { set.Apply(next.Config.MCP) })
	if len(snap.Config.MCP.Servers) > 0 && snap.Keys.Len() == 0 {
		log.Warn("the MCP gateway only accepts pg_ keys and none exists — create one with: promptgate keys create <name>")
	}
	return func() { gw.Close(); set.Close() }
}

// guardLLM lets the MCP gateway's guardrails ask a model, through the
// providers of the live config, like the model pipeline's do.
func guardLLM(pool *proxy.Pool) func(*snapshot.Snapshot) guard.LLM {
	fwd := proxy.NewForwarder(pool)
	return func(s *snapshot.Snapshot) guard.LLM { return pipeline.GuardLLM(fwd, s.Providers) }
}
