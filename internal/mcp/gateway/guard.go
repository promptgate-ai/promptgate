// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/guard/restore"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// codeGuardBlocked answers a request a guardrail refused.
const codeGuardBlocked = -32001

// statusGuardBlocked logs a refusal like the model pipeline does.
const statusGuardBlocked = http.StatusUnprocessableEntity

// resultSkip are result members that hold no text a model reads:
// binary data, media types and protocol metadata.
var resultSkip = map[string]bool{
	"_meta": true, "type": true, "mimeType": true, "data": true, "blob": true,
	"annotations": true, "resultType": true,
}

// guarded runs one request's guardrails: what the agent sends counts as
// content of role assistant (the model wrote it), what a server returns
// as role tool, so a guard covers MCP exactly where it covers the same
// roles in model traffic.
type guarded struct {
	set   *guard.Set
	req   *guard.Request
	vault *guard.Vault // redacted argument values, restored in the result
}

// guards returns the request's guardrails — global, guardrails.mcp of
// the server, the key's — or nil when none apply.
func (g *Gateway) guards(ctx context.Context, rq *req, server string) (*guarded, *mcp.Message) {
	set, err := rq.snap.Guards.ForMCP(server, rq.key.Name)
	if err != nil {
		return nil, fail(mcp.CodeInternalError, "guardrail configuration error: %v", err)
	}
	if set == nil {
		return nil, nil
	}
	gr := &guard.Request{Key: rq.key.Name, IP: rq.ip, Time: time.Now(), Ctx: ctx}
	if g.opts.GuardLLM != nil {
		gr.LLM = g.opts.GuardLLM(rq.snap)
	}
	return &guarded{set: set, req: gr}, nil
}

// args inspects params.<field> (the arguments; "" for a request that
// has none, which still meets ip_allowlist and time_window) and returns
// params with masked or redacted values.
func (gd *guarded) args(c *call, params jsontext.Value, field string) (jsontext.Value, *mcp.Message) {
	var raw jsontext.Value
	if field != "" {
		raw = member(params, field)
	}
	res, err := gd.set.InspectValue(raw, guard.ValueOptions{Role: guard.RoleAssistant, Request: true}, gd.req)
	if err != nil {
		return nil, fail(mcp.CodeInvalidParams, "invalid params: %v", err)
	}
	c.note(res)
	if res.Blocked != nil {
		c.status = blockStatus(res)
		return nil, fail(codeGuardBlocked, "%s", res.Message)
	}
	gd.vault = res.Vault
	if res.Rewritten {
		if params, err = jsonsniff.Set(params, field, res.Body); err != nil {
			return nil, fail(mcp.CodeInvalidParams, "invalid params: %v", err)
		}
	}
	return params, nil
}

// result inspects a server's answer and restores redacted arguments in
// it. A blocked tool result becomes an isError result with the reason,
// so the model learns why; other blocked answers become errors. Error
// responses pass unchanged.
func (gd *guarded) result(c *call, method string, resp *mcp.Message) *mcp.Message {
	if resp.Kind() != mcp.KindResult {
		return resp
	}
	res, err := gd.set.InspectValue(resp.Result, guard.ValueOptions{Role: guard.RoleTool, Skip: resultSkip}, gd.req)
	if err != nil {
		return resp
	}
	c.note(res)
	if b := res.Blocked; b != nil {
		c.status = blockStatus(res)
		msg := fmt.Sprintf("The server's answer was withheld by guardrail %s: %s detected.", b.Guard, strings.ReplaceAll(b.Kind, "_", " "))
		if method != mcp.MethodToolsCall {
			return fail(codeGuardBlocked, "%s", msg)
		}
		c.err = errors.New(msg)
		blocked, _ := json.Marshal(map[string]any{"isError": true,
			"content": []map[string]string{{"type": "text", "text": msg}}})
		resp.Result = blocked
		return resp
	}
	if res.Rewritten {
		resp.Result = res.Body
	}
	if gd.vault != nil {
		resp.Result = restore.Bytes(gd.vault, resp.Result)
	}
	return resp
}

// done is result for a request that may have no guardrails.
func (gd *guarded) done(c *call, method string, resp *mcp.Message) *mcp.Message {
	if gd == nil {
		return resp
	}
	return gd.result(c, method, resp)
}

func blockStatus(res guard.Result) int {
	if res.Status != 0 {
		return res.Status
	}
	return statusGuardBlocked
}

// note books what the guards found for the request log.
func (c *call) note(res guard.Result) {
	if s := res.Summary(); s != "" {
		if c.guard != "" {
			c.guard += "; "
		}
		c.guard += s
	}
	c.saved += int64(res.Saved)
	c.drySaved += int64(res.DrySaved)
}
