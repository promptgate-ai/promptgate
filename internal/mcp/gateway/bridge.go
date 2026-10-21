// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// Bridge calls an AI Gateway endpoint for the MCP gateway: through the
// model pipeline, as the agent — its key, its address — so the
// endpoint's limits, budgets, guardrails and logging apply unchanged.
type Bridge interface {
	Endpoint(ctx context.Context, c BridgeCall) (status int, body []byte, err error)
}

// BridgeCall is one endpoint request on behalf of an agent.
type BridgeCall struct {
	Slug       string
	Body       []byte // {"variables": …} or {"messages": …}
	Credential string // the agent's pg_ key
	RemoteAddr string
	Forwarded  string // the agent's X-Forwarded-For, if any
}

// HandlerBridge serves endpoint calls with the gateway's own HTTP
// handler, in process; mount is surfaces.ai_gateway.mount.
func HandlerBridge(h http.Handler, mount string) Bridge { return handlerBridge{h, mount} }

type handlerBridge struct {
	h     http.Handler
	mount string
}

func (b handlerBridge) Endpoint(ctx context.Context, c BridgeCall) (int, []byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, b.mount+"/"+c.Slug, bytes.NewReader(c.Body))
	if err != nil {
		return 0, nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.Credential)
	r.Header.Set("Content-Type", "application/json")
	if c.Forwarded != "" {
		r.Header.Set("X-Forwarded-For", c.Forwarded)
	}
	r.RemoteAddr = c.RemoteAddr
	w := &recorder{header: http.Header{}, status: http.StatusOK}
	b.h.ServeHTTP(w, r)
	return w.status, w.body.Bytes(), nil
}

// recorder collects an in-process response.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (w *recorder) Header() http.Header { return w.header }
func (w *recorder) Write(b []byte) (int, error) {
	w.wrote = true
	return w.body.Write(b)
}
func (w *recorder) WriteHeader(status int) {
	if !w.wrote {
		w.status, w.wrote = status, true
	}
}
func (w *recorder) Flush() {}

// endpointTools are the AI Gateway endpoints the key may call, as tools.
func (g *Gateway) endpointTools(rq *req) []jsontext.Value {
	cfg := rq.snap.Config.MCP
	if g.opts.Bridge == nil || !cfg.EndpointTools() || !rq.key.UsesMCPServer(config.MCPEndpoints) || rq.snap.Endpoints == nil {
		return nil
	}
	var out []jsontext.Value
	for _, ep := range rq.snap.Endpoints.All() {
		if g.endpointAllowed(rq, ep) {
			out = append(out, EndpointTool(ep, cfg.Separator))
		}
	}
	return out
}

// EndpointTool is an endpoint's tool definition, named
// endpoint<sep><slug>.
func EndpointTool(ep *endpoint.Endpoint, sep string) jsontext.Value {
	in, outSchema := ep.ToolSchemas()
	desc := ep.Config.Description
	if desc == "" {
		desc = "Runs the AI Gateway endpoint " + ep.Slug + "."
	}
	def := map[string]any{"name": config.MCPEndpoints + sep + ep.Slug, "description": desc, "inputSchema": jsontext.Value(in)}
	if outSchema != nil {
		def["outputSchema"] = jsontext.Value(outSchema)
	}
	b, _ := json.Marshal(def, json.Deterministic(true))
	return b
}

func (g *Gateway) endpointAllowed(rq *req, ep *endpoint.Endpoint) bool {
	return ep.Config.AsTool() && rq.key.AllowsMCPTool(config.MCPEndpoints, ep.Slug) && rq.key.AllowsEndpoint(ep.Slug)
}

// callEndpoint runs a tool call on an endpoint. Its answer becomes text
// content — and structuredContent when an object output_schema checked
// it; a refusal (invalid variables, limits, guardrails) an isError
// result with the reason, so the model can correct itself.
func (g *Gateway) callEndpoint(ctx context.Context, rq *req, c *call, name, slug string, args jsontext.Value) *mcp.Message {
	c.server, c.name = config.MCPEndpoints, slug
	ep, ok := (*endpoint.Endpoint)(nil), false
	if rq.snap.Endpoints != nil {
		ep, ok = rq.snap.Endpoints.Get(slug)
	}
	if g.opts.Bridge == nil || !rq.snap.Config.MCP.EndpointTools() || !ok || !g.endpointAllowed(rq, ep) {
		c.server, c.name = "", name
		return fail(mcp.CodeInvalidParams, "Unknown tool: %s", name)
	}
	body, err := ep.ToolArguments(args)
	if err != nil {
		return fail(mcp.CodeInvalidParams, "invalid params: arguments: %v", err)
	}
	status, resp, err := g.opts.Bridge.Endpoint(ctx, BridgeCall{Slug: slug, Body: body, Credential: rq.cred,
		RemoteAddr: rq.remote, Forwarded: rq.forwarded})
	if err != nil {
		c.status = http.StatusBadGateway
		return fail(mcp.CodeInternalError, "endpoint %s: %v", slug, err)
	}
	c.status = status
	_, structured := ep.ToolSchemas()
	return result(endpointResult(c, status, resp, structured != nil))
}

// endpointResult turns an OpenAI-shaped endpoint answer into a tool
// result.
func endpointResult(c *call, status int, body []byte, structured bool) map[string]any {
	text := func(s string) []map[string]string { return []map[string]string{{"type": "text", "text": s}} }
	if status != http.StatusOK {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		msg := string(body)
		if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		c.err = errors.New(msg)
		return map[string]any{"isError": true, "content": text(msg)}
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &r) != nil || len(r.Choices) == 0 {
		c.err = errors.New("the endpoint's answer has no message")
		return map[string]any{"isError": true, "content": text(c.err.Error())}
	}
	answer := r.Choices[0].Message.Content
	out := map[string]any{"content": text(answer)}
	if structured {
		var obj map[string]any
		if json.Unmarshal([]byte(answer), &obj) == nil {
			out["structuredContent"] = jsontext.Value(answer)
		}
	}
	return out
}
