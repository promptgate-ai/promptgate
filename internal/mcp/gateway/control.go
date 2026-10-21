// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
)

// controlTools are PromptGate's own tools the key may use, named
// promptgate<sep><tool>: none without keys[].control, the read tools
// with read, all with write.
func (g *Gateway) controlTools(rq *req) []jsontext.Value {
	if g.opts.Control == nil || !rq.key.Control.Reads() {
		return nil
	}
	defs := g.opts.Control.Tools(rq.key.Control.Writes())
	sep := rq.snap.Config.MCP.Separator
	for i, def := range defs {
		var d struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(def, &d)
		name, _ := json.Marshal(config.MCPControl + sep + d.Name)
		if out, err := jsonsniff.Set(def, "name", name); err == nil {
			defs[i] = out
		}
	}
	return defs
}

// callControl runs one of PromptGate's own tools. A tool the key may not
// use answers like one that doesn't exist.
func (g *Gateway) callControl(ctx context.Context, rq *req, c *call, name, tool string, args jsontext.Value) *mcp.Message {
	c.server, c.name = config.MCPControl, tool
	if g.opts.Control == nil || !rq.key.Control.Reads() {
		c.server, c.name = "", name
		return fail(mcp.CodeInvalidParams, "Unknown tool: %s", name)
	}
	res, err := g.opts.Control.Call(ctx, control.Caller{Key: rq.key.Name, IP: rq.ip.String()}, rq.key.Control.Writes(), tool, args)
	switch {
	case control.IsUnknown(err):
		c.server, c.name = "", name
		return fail(mcp.CodeInvalidParams, "Unknown tool: %s", name)
	case err != nil:
		return fail(mcp.CodeInternalError, "%s: %v", name, err)
	}
	return result(res)
}
