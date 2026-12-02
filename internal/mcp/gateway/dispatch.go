// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/netip"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// capabilities are what the gateway offers agents: the servers' tools,
// prompts and resources. Lists may change on reload, but the gateway
// sends no notifications, so it promises no listChanged.
var capabilities = jsontext.Value(`{"tools":{},"prompts":{},"resources":{}}`)

// logSetLevel is a legacy method agents may send; the gateway forwards
// no log messages, so there is nothing to set.
const logSetLevel = "logging/setLevel"

// Do handles one request in process — what `promptgate mcp call` uses.
// key may be nil for full access.
func (g *Gateway) Do(ctx context.Context, key *auth.Key, m *mcp.Message, notify func(*mcp.Message)) *mcp.Message {
	if key == nil {
		key = &auth.Key{}
	}
	// The command line runs on this machine.
	return g.handle(ctx, &req{key: key, snap: g.opts.Snapshot(), era: mcp.EraLegacy, notify: notify,
		ip: netip.AddrFrom4([4]byte{127, 0, 0, 1})}, m)
}

// handle answers one request.
func (g *Gateway) handle(ctx context.Context, rq *req, m *mcp.Message) *mcp.Message {
	start := time.Now()
	ctx, done := track(ctx, rq, m)
	defer done()
	c := &call{}
	var resp *mcp.Message
	switch m.Method {
	case mcp.MethodPing, logSetLevel:
		resp = result(struct{}{})
	case mcp.MethodDiscover:
		resp = result(mcp.DiscoverResult{ResultType: mcp.ResultComplete, SupportedVersions: mcp.ModernVersions(),
			Capabilities: capabilities, Meta: serverInfoMeta()})
	case mcp.MethodInitialize:
		resp = mcp.NewError(nil, mcp.Errorf(mcp.CodeInvalidRequest, "invalid request: initialize opens a session; this request already has one"))
	case mcp.MethodToolsList:
		resp = g.list(ctx, rq, c, m, servers.Tools)
	case mcp.MethodPromptsList:
		resp = g.list(ctx, rq, c, m, servers.Prompts)
	case mcp.MethodResourcesList:
		resp = g.list(ctx, rq, c, m, servers.Resources)
	case mcp.MethodResourceTemplatesList:
		resp = g.list(ctx, rq, c, m, servers.ResourceTemplates)
	case mcp.MethodToolsCall:
		resp = g.callTool(ctx, rq, c, m)
	case mcp.MethodPromptsGet:
		resp = g.getPrompt(ctx, rq, c, m)
	case mcp.MethodResourcesRead:
		resp = g.readResource(ctx, rq, c, m)
	default:
		resp = mcp.NewError(nil, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found: %s", m.Method))
	}
	resp.ID = m.ID
	if rq.era == mcp.EraModern && resp.Kind() == mcp.KindResult {
		resp.Result = mcp.WithResultType(resp.Result)
	}
	g.record(rq, m, c, resp, start)
	return resp
}

// initialize opens a legacy session in the version the agent asked for,
// or the newest legacy one when PromptGate doesn't speak it.
func (g *Gateway) initialize(w http.ResponseWriter, rq *req, m *mcp.Message) {
	p, e := mcp.Initialize(m)
	if e != nil {
		writeError(w, m.ID, e, http.StatusBadRequest)
		return
	}
	v := mcp.NegotiateLegacy(p.ProtocolVersion)
	s := g.sessions.create(rq.key.Name, v, p.ClientInfo)
	s.elicit = v != mcp.Version20250326 && elicitsForm(p.Capabilities) // before its id is out
	resp := result(mcp.InitializeResult{ProtocolVersion: v, Capabilities: capabilities, ServerInfo: upstream.Client})
	resp.ID = m.ID
	w.Header().Set(mcp.HeaderSessionID, s.id)
	writeMessage(w, resp, http.StatusOK)
}

func serverInfoMeta() jsontext.Value {
	b, _ := json.Marshal(map[string]mcp.Implementation{mcp.MetaServerInfo: upstream.Client})
	return b
}

// result builds a result message; the id is set by handle.
func result(v any) *mcp.Message {
	m, err := mcp.NewResult(nil, v)
	if err != nil {
		return mcp.NewError(nil, mcp.Errorf(mcp.CodeInternalError, "internal error: %v", err))
	}
	return m
}

func fail(code int64, format string, args ...any) *mcp.Message {
	return mcp.NewError(nil, mcp.Errorf(code, format, args...))
}

func writeError(w http.ResponseWriter, id jsontext.Value, e *mcp.Error, status int) {
	writeMessage(w, mcp.NewError(id, e), status)
}

func writeMessage(w http.ResponseWriter, m *mcp.Message, status int) {
	b, err := m.Encode()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
