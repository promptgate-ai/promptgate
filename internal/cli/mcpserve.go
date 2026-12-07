// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/promptgate-ai/promptgate/internal/admin"
	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
	mcpgateway "github.com/promptgate-ai/promptgate/internal/mcp/gateway"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/pipeline"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/ui"
)

// mcpMount is what the MCP gateway needs from start.
type mcpMount struct {
	observe             event.Observer
	events              *ops.Bus
	configPath, logPath string // logPath: "" with logging.store off
	check               func(config.Overlay) error
	reload              func(context.Context) error
	tokens              *oauth.Manager // nil: OAuth unavailable
	audit               *audit.Log     // nil: no request log, so no trail and no write tools
}

// serverExtras is what remote MCP servers need beyond their entries.
func serverExtras(cfg *config.Config, tokens *oauth.Manager) servers.Extras {
	x := servers.Extras{SSRF: cfg.Security.SSRF}
	if tokens != nil {
		x.OAuth = func(conn string) upstream.Authorizer { return tokens.For(conn) }
	}
	return x
}

// mountMCP serves the MCP gateway on surfaces.mcp_gateway.mount and the
// Management API on surfaces.management.mount, and keeps the MCP
// servers in line with the config on every reload. The
// returned stop ends the sessions and the servers — local programs
// included — once the gateway has drained.
func mountMCP(srv *server.Server, snap *snapshot.Snapshot, log *slog.Logger, m mcpMount) (gw *mcpgateway.Gateway, tools *control.Control, stop func(), err error) {
	ctl := control.Options{Snapshot: srv.Current, ConfigPath: m.configPath, LogPath: m.logPath, Check: m.check, Reload: m.reload}
	if m.audit != nil {
		// Changes through PromptGate's own tools go into the same audit
		// trail as the web UI's.
		ctl.Audit = m.audit.Record
	}
	tools = control.New(ctl)
	// The Management API serves the same tools over plain HTTP.
	srv.Mount(snap.Config.Surfaces.Management.Mount, admin.New(admin.Options{Snapshot: srv.Current, Control: tools, Log: log}))
	set := servers.New(srv.Pool(), log)
	set.SetEvents(m.events)
	set.SetExtras(serverExtras(snap.Config, m.tokens))
	set.Apply(snap.Config.MCP)
	// Tool pins live in the request log's database; without one,
	// pinning is off.
	var pins *store.PinStore
	if m.logPath != "" {
		if pins, err = store.OpenPins(m.logPath); err != nil {
			set.Close()
			return nil, nil, nil, err
		}
	}
	gw = mcpgateway.New(mcpgateway.Options{Snapshot: srv.Current, Servers: set, Log: log, Observe: m.observe, Events: m.events,
		GuardLLM: guardLLM(srv.Pool()),
		// The plain handler: Wrap (metrics) comes later and counts the
		// agent's request already.
		Bridge:  mcpgateway.HandlerBridge(srv.Handler(), snap.Config.Surfaces.AIGateway.Mount),
		Control: tools, Audit: auditOf(m.audit), Pins: pinsOf(pins)})
	srv.Route(snap.Config.Surfaces.MCPGateway.Mount, gw)
	srv.OnReload(func(next *snapshot.Snapshot) {
		set.SetExtras(serverExtras(next.Config, m.tokens))
		set.Apply(next.Config.MCP)
	})
	if len(snap.Config.MCP.Servers) > 0 && snap.Keys.Len() == 0 {
		log.Warn("the MCP gateway only accepts pg_ keys and none exists — create one with: promptgate keys create <name>")
	}
	return gw, tools, func() {
		gw.Close()
		set.Close()
		if pins != nil {
			pins.Close()
		}
	}, nil
}

// pinsOf keeps a nil store a nil interface, so the gateway sees "off".
func pinsOf(p *store.PinStore) mcpgateway.Pins {
	if p == nil {
		return nil
	}
	return p
}

// mcpPanel shows the gateway's servers on the web UI's MCP pages.
type mcpPanel struct{ gw *mcpgateway.Gateway }

func (p mcpPanel) Status() []ui.MCPStatus {
	var out []ui.MCPStatus
	for _, s := range p.gw.Status() {
		st := ui.MCPStatus{Name: s.Name, Transport: s.Transport, Target: s.Target, Disabled: s.Disabled,
			Connected: s.State.Connected, Error: s.State.Err, Tools: s.Tools}
		if s.State.Connected {
			st.Era, st.Version = s.State.Info.Era.String(), s.State.Info.Version
		}
		out = append(out, st)
	}
	return out
}

func (p mcpPanel) Tools(ctx context.Context, server string) ([]ui.MCPTool, error) {
	items, err := p.gw.ServerTools(ctx, server)
	out := make([]ui.MCPTool, 0, len(items))
	for _, it := range items {
		out = append(out, ui.MCPTool{Name: it.Name, Description: it.Description})
	}
	return out, err
}

func (p mcpPanel) Restart(server string) error { return p.gw.Restart(server) }

func (p mcpPanel) Pins(ctx context.Context, server string) ([]ui.MCPPin, error) {
	st, ok := p.gw.PinStore().(*store.PinStore)
	if !ok {
		return nil, nil
	}
	pins, err := st.Pins(ctx, server)
	out := make([]ui.MCPPin, 0, len(pins))
	for _, pin := range pins {
		u := ui.MCPPin{Server: pin.Server, Tool: pin.Tool, Seen: pin.Seen, Accepted: pin.Accepted, AcceptedBy: pin.AcceptedBy,
			Pinned: pin.Definition}
		if pin.Pending != "" {
			u.Changed, u.ChangedAt = pin.PendingDef, pin.PendingAt
		}
		out = append(out, u)
	}
	return out, err
}

func (p mcpPanel) AcceptPin(ctx context.Context, server, tool, by string) ([]string, error) {
	st, ok := p.gw.PinStore().(*store.PinStore)
	if !ok {
		return nil, ui.ErrNothingWaiting
	}
	tools, err := st.Accept(ctx, server, tool, by, time.Now())
	if errors.Is(err, store.ErrNothingPending) {
		return nil, ui.ErrNothingWaiting
	}
	return tools, err
}

// guardLLM lets the MCP gateway's guardrails ask a model, through the
// providers of the live config, like the model pipeline's do.
func guardLLM(pool *proxy.Pool) func(*snapshot.Snapshot) guard.LLM {
	fwd := proxy.NewForwarder(pool)
	return func(s *snapshot.Snapshot) guard.LLM { return pipeline.GuardLLM(fwd, s.Providers) }
}

// auditOf is the trail's Record, nil without a trail.
func auditOf(l *audit.Log) func(context.Context, audit.Entry) error {
	if l == nil {
		return nil
	}
	return l.Record
}
