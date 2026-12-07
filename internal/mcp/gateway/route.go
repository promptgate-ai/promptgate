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
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// callTool routes tools/call <server><sep><tool> to the server under
// the tool's own name. A tool the key or the server's filter doesn't
// allow is answered exactly like one that doesn't exist.
func (g *Gateway) callTool(ctx context.Context, rq *req, c *call, m *mcp.Message) *mcp.Message {
	p, e := mcp.Call(m)
	if e != nil {
		return mcp.NewError(nil, e)
	}
	server, tool, ok := servers.Split(p.Name, rq.snap.Config.MCP.Separator)
	switch {
	case ok && server == config.MCPEndpoints:
		return g.callEndpoint(ctx, rq, c, p.Name, tool, p.Arguments)
	case ok && server == config.MCPControl && (tool == findTools || tool == callTool) && rq.snap.Config.MCP.ToolSearch != "" &&
		rq.snap.Config.MCP.ToolSearch != config.ToolSearchOff:
		if tool == findTools {
			c.server, c.name = config.MCPControl, tool
			return g.findTools(ctx, rq, c, p.Arguments)
		}
		return g.callFound(ctx, rq, c, m, p.Arguments)
	case ok && server == config.MCPControl:
		return g.callControl(ctx, rq, c, p.Name, tool, p.Arguments)
	}
	c.server, c.name = server, tool
	srv, found := g.opts.Servers.Get(server)
	if !ok || !found || !srv.Config.Tools.Allowed(tool) || !rq.key.AllowsMCPTool(server, tool) {
		c.server, c.name = "", p.Name // not a server's tool: log the name as sent
		return fail(mcp.CodeInvalidParams, "Unknown tool: %s", p.Name)
	}
	if rej := g.checkPin(ctx, rq, c, srv, tool, p.Name); rej != nil {
		return rej
	}
	class, rej := g.checkAccess(ctx, rq, c, srv, tool, p.Name)
	if rej != nil {
		return rej
	}
	params, err := rename(m.Params, "name", tool)
	if err != nil {
		return fail(mcp.CodeInvalidParams, "invalid params: %v", err)
	}
	approved, rej := g.approve(ctx, rq, c, p.Name, class, &params)
	if rej != nil {
		return rej
	}
	gd, rej := g.guards(ctx, rq, server)
	if rej != nil {
		return rej
	}
	if gd != nil {
		if params, rej = gd.args(c, params, "arguments"); rej != nil {
			return rej
		}
	}
	// From the arguments as the server gets them: a redacted value must
	// not reach it through a header either.
	h, ok := g.paramHeaders(ctx, rq, srv, tool, member(params, "arguments"))
	if !ok {
		return fail(mcp.CodeInvalidParams, "Unknown tool: %s", p.Name)
	}
	if rej := g.admit(rq, c, server, tool); rej != nil {
		return rej
	}
	return g.wrap(approved, gd.done(c, mcp.MethodToolsCall, g.forward(ctx, rq, c, srv, mcp.MethodToolsCall, params, h)))
}

// getPrompt routes prompts/get <server><sep><prompt>.
func (g *Gateway) getPrompt(ctx context.Context, rq *req, c *call, m *mcp.Message) *mcp.Message {
	p, e := mcp.Call(m)
	if e != nil {
		return mcp.NewError(nil, e)
	}
	server, prompt, ok := servers.Split(p.Name, rq.snap.Config.MCP.Separator)
	c.server, c.name = server, prompt
	srv, found := g.opts.Servers.Get(server)
	if !ok || !found || !rq.key.AllowsMCPServer(server) {
		c.server, c.name = "", p.Name
		return fail(mcp.CodeInvalidParams, "Unknown prompt: %s", p.Name)
	}
	params, err := rename(m.Params, "name", prompt)
	if err != nil {
		return fail(mcp.CodeInvalidParams, "invalid params: %v", err)
	}
	gd, rej := g.guards(ctx, rq, server)
	if rej != nil {
		return rej
	}
	if gd != nil {
		if params, rej = gd.args(c, params, "arguments"); rej != nil {
			return rej
		}
	}
	if rej := g.admit(rq, c, server, ""); rej != nil {
		return rej
	}
	return gd.done(c, mcp.MethodPromptsGet, g.forward(ctx, rq, c, srv, mcp.MethodPromptsGet, params, nil))
}

// readResource routes resources/read by URI. Resource URIs keep the
// servers' own form, so the server is found through the lists: a
// resource it lists, else the template with the longest literal start
// that matches.
func (g *Gateway) readResource(ctx context.Context, rq *req, c *call, m *mcp.Message) *mcp.Message {
	var p struct {
		URI string `json:"uri"`
	}
	if len(m.Params) > 0 {
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return fail(mcp.CodeInvalidParams, "invalid params: %v", err)
		}
	}
	if p.URI == "" {
		return fail(mcp.CodeInvalidParams, "invalid params: uri is required")
	}
	c.name = p.URI
	srv, ok := g.resourceServer(ctx, rq, p.URI)
	if !ok {
		return mcp.NewError(nil, mcp.Errorf(mcp.CodeResourceNotFound, "Resource not found").WithData(map[string]string{"uri": p.URI}))
	}
	c.server = srv.Name
	gd, rej := g.guards(ctx, rq, srv.Name)
	if rej != nil {
		return rej
	}
	if gd != nil {
		if _, rej = gd.args(c, m.Params, ""); rej != nil {
			return rej
		}
	}
	if rej := g.admit(rq, c, srv.Name, ""); rej != nil {
		return rej
	}
	return gd.done(c, mcp.MethodResourcesRead, g.forward(ctx, rq, c, srv, mcp.MethodResourcesRead, m.Params, nil))
}

func (g *Gateway) resourceServer(ctx context.Context, rq *req, uri string) (servers.Server, bool) {
	ttl := rq.snap.Config.MCP.ListTTL.Std()
	var best servers.Server
	bestLen := 0
	for _, srv := range g.opts.Servers.All() {
		if !rq.key.AllowsMCPServer(srv.Name) {
			continue
		}
		if items, _, err := g.lists.get(ctx, srv, servers.Resources, ttl); err == nil {
			for _, it := range items {
				if it.Name == uri {
					return srv, true
				}
			}
		}
		templates, _, err := g.lists.get(ctx, srv, servers.ResourceTemplates, ttl)
		if err != nil {
			continue
		}
		for _, t := range templates {
			prefix, _, _ := strings.Cut(t.Name, "{")
			if len(prefix) > bestLen && strings.HasPrefix(uri, prefix) {
				best, bestLen = srv, len(prefix)
			}
		}
	}
	return best, bestLen > 0
}

// paramHeaders are the Mcp-Param-* headers a modern HTTP server wants
// for a call, from the x-mcp-header annotations of the tool's schema.
// ok is false for a tool with broken annotations, which agents never
// saw listed.
func (g *Gateway) paramHeaders(ctx context.Context, rq *req, srv servers.Server, tool string, args jsontext.Value) (http.Header, bool) {
	if srv.Config.Stdio() {
		return nil, true
	}
	items, info, err := g.lists.get(ctx, srv, servers.Tools, rq.snap.Config.MCP.ListTTL.Std())
	if err != nil || info.Era != mcp.EraModern {
		return nil, true // the call itself reports an unreachable server
	}
	for _, it := range items {
		if it.Name != tool || !bytes.Contains(it.Raw, []byte("x-mcp-header")) {
			continue
		}
		ph, err := mcp.ParamHeaders(member(it.Raw, "inputSchema"))
		if err != nil {
			return nil, false
		}
		h := http.Header{}
		mcp.SetParamHeaders(h, ph, args)
		return h, true
	}
	return nil, true
}

// forward sends a request to its server and answers with the server's
// response. A server that can't be reached is an internal error that
// names it.
func (g *Gateway) forward(ctx context.Context, rq *req, c *call, srv servers.Server, method string, params jsontext.Value, h http.Header) *mcp.Message {
	resp, err := srv.Conn.Call(ctx, method, params, upstream.CallOptions{Notify: rq.notify, Headers: h})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			c.status = statusCancelled
			return fail(mcp.CodeInternalError, "request cancelled")
		}
		c.status = http.StatusBadGateway
		g.opts.Log.Warn("mcp server call failed", "server", srv.Name, "method", method, "err", err)
		return fail(mcp.CodeInternalError, "MCP server %s: %v", srv.Name, err)
	}
	return resp
}

// statusCancelled logs a request the agent gave up on (nginx's 499).
const statusCancelled = 499

// rename sets params.<key> to name, keeping the rest byte for byte.
func rename(params jsontext.Value, key, name string) (jsontext.Value, error) {
	v, _ := json.Marshal(name)
	return jsonsniff.Set(params, key, v)
}
