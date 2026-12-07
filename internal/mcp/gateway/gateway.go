// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package gateway is the MCP gateway surface: one Streamable HTTP
// endpoint in front of every server under mcp.servers. Agents speak
// either protocol era — a modern request carries its version in _meta
// and is served statelessly, an initialize opens a legacy session — and
// see the servers' tools and prompts named <server><sep><name>.
package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

// Options wire the gateway to the live config and the servers.
type Options struct {
	Snapshot func() *snapshot.Snapshot
	Servers  *servers.Set
	Log      *slog.Logger
	// Observe receives one event per request (the request log, console
	// and metrics); may be nil.
	Observe event.Observer
	// GuardLLM lets guardrails that ask a model (pii_contextual, prompt_injection_contextual) do so;
	// nil leaves them to their failure policy.
	GuardLLM func(*snapshot.Snapshot) guard.LLM
	// Bridge serves the AI Gateway endpoints as tools; nil leaves them
	// out.
	Bridge Bridge
	// Control serves PromptGate's own tools to keys with control: read
	// or write; nil leaves them out.
	Control *control.Control
	// Events receives operational events (rate limit refusals); may be
	// nil.
	Events *ops.Bus
	// Audit records approvals of tool calls; nil records none.
	Audit func(context.Context, audit.Entry) error
	// Pins keeps the tool definitions servers were pinned with; nil
	// (no request log) leaves pinning off.
	Pins Pins
}

// Gateway serves the MCP endpoint. It is safe for concurrent use.
type Gateway struct {
	opts      Options
	sessions  *sessions
	lists     *lists
	limiter   *ratelimit.Limiter // outlives snapshots: reloads keep counters
	approvals *approvals
	pins      *pinCache
}

// New returns a gateway; mount it with Handler.
func New(o Options) *Gateway {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	g := &Gateway{opts: o, sessions: newSessions(), lists: newLists(), limiter: ratelimit.New(), approvals: newApprovals(),
		pins: &pinCache{now: time.Now}}
	g.limiter.OnDeny(o.Events.LimitDenied())
	return g
}

// ServeHTTP answers POST (messages) and DELETE (end a legacy session).
// GET would open a stream for server-initiated messages, which
// PromptGate doesn't send: 405, as the transport allows.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		writeError(w, nil, mcp.Errorf(mcp.CodeInvalidRequest, "Origin %q may not use this endpoint", r.Header.Get("Origin")), http.StatusForbidden)
		return
	}
	snap := g.opts.Snapshot()
	key, ok := snap.Keys.Lookup(credential(r))
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="PromptGate"`)
		writeError(w, nil, mcp.Errorf(mcp.CodeInvalidRequest, "Unauthorized: send a PromptGate key (pg_…) as Authorization: Bearer"), http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodDelete {
		g.endSession(w, r, key)
		return
	}
	limit := snap.Config.MCP.MaxResultBytes
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, nil, mcp.Errorf(mcp.CodeInvalidRequest, "request larger than %d bytes", limit), http.StatusRequestEntityTooLarge)
			return
		}
		writeError(w, nil, mcp.Errorf(mcp.CodeParseError, "parse error"), http.StatusBadRequest)
		return
	}
	rq := &req{key: key, snap: snap, ip: clientip.From(r, snap.TrustedProxies),
		cred: credential(r), remote: r.RemoteAddr, forwarded: r.Header.Get("X-Forwarded-For")}
	if t := snap.Config.Telemetry; t.Traced() {
		rq.trace = tracectx.Start(r.Header, t.OTLP.Traces.SampleRate())
	}
	g.post(w, r, rq, body)
}

// credential reads a pg_ key. MCP has no provider keys to pass through,
// so the gateway accepts pg_ keys in every auth mode.
func credential(r *http.Request) string {
	if c := auth.Credential(r.Header); strings.HasPrefix(c, auth.KeyPrefix) {
		return c
	}
	return ""
}

// sameOrigin guards against DNS rebinding as the transport requires:
// a browser request (it carries Origin) must come from the host it is
// sent to, or from a page on this machine. Agents send no Origin.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return loopback(u.Hostname()) && loopback(hostOnly(r.Host))
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (g *Gateway) endSession(w http.ResponseWriter, r *http.Request, key *auth.Key) {
	id := r.Header.Get(mcp.HeaderSessionID)
	switch {
	case id == "":
		writeError(w, nil, mcp.Errorf(mcp.CodeInvalidRequest, "Bad Request: %s header is required", mcp.HeaderSessionID), http.StatusBadRequest)
	case g.sessions.remove(id, key.Name):
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, nil, mcp.Errorf(mcp.CodeInvalidRequest, "Session not found"), http.StatusNotFound)
	}
}

// Close ends every legacy session.
func (g *Gateway) Close() { g.sessions.clear() }
