// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// list answers tools/list, prompts/list, resources/list and
// resources/templates/list with the merged lists of the servers the key
// may use. A failing server is left out and named in _meta. The merged
// list comes in one page.
func (g *Gateway) list(ctx context.Context, rq *req, c *call, m *mcp.Message, k servers.Kind) *mcp.Message {
	var p mcp.ListParams
	if len(m.Params) > 0 {
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return fail(mcp.CodeInvalidParams, "invalid params: %v", err)
		}
	}
	if p.Cursor != "" {
		return fail(mcp.CodeInvalidParams, "invalid params: unknown cursor")
	}
	items, down := g.merged(ctx, rq, c, k)
	if k == servers.Tools && g.searching(rq, len(items)) {
		items = searchTools(rq.snap.Config.MCP.Separator)
	}
	// Written out directly: the items are valid JSON already, and a
	// merged list holds hundreds of them.
	var b bytes.Buffer
	b.WriteString(`{"` + k.Field + `":[`)
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(it)
	}
	b.WriteByte(']')
	if down != nil {
		meta, _ := json.Marshal(map[string]any{metaUnavailable: down})
		b.WriteString(`,"_meta":`)
		b.Write(meta)
	}
	b.WriteByte('}')
	return result(jsontext.Value(b.Bytes()))
}

// merged is what the key may see of every server's list, endpoint and
// PromptGate's own tools included, and the servers that failed.
func (g *Gateway) merged(ctx context.Context, rq *req, c *call, k servers.Kind) ([]jsontext.Value, []string) {
	all := g.opts.Servers.All()
	g.lists.prune(all)
	parts := make([][]jsontext.Value, len(all))
	found := make([][]guard.Finding, len(all))
	errs := make([]error, len(all))
	var wg sync.WaitGroup
	for i, srv := range all {
		if k == servers.Tools && !rq.key.UsesMCPServer(srv.Name) || k != servers.Tools && !rq.key.AllowsMCPServer(srv.Name) {
			continue
		}
		wg.Go(func() { parts[i], found[i], errs[i] = g.serverList(ctx, rq, srv, k) })
	}
	wg.Wait()
	var merged guard.Result
	for _, fs := range found {
		merged.Findings = mergeFindings(merged.Findings, fs)
	}
	c.note(merged)
	items := []jsontext.Value{}
	var down []string
	for i, err := range errs {
		if err != nil {
			g.opts.Log.Warn("mcp server left out of "+k.Method, "server", all[i].Name, "err", err)
			down = append(down, all[i].Name)
			continue
		}
		items = append(items, parts[i]...)
	}
	if k == servers.Tools {
		items = append(items, g.endpointTools(rq)...)
		items = append(items, g.controlTools(rq)...)
	}
	return items, down
}

// serverList is one server's part of a merged list, renamed for agents.
func (g *Gateway) serverList(ctx context.Context, rq *req, srv servers.Server, k servers.Kind) ([]jsontext.Value, []guard.Finding, error) {
	e, err := g.lists.entry(ctx, srv, k, rq.snap.Config.MCP.ListTTL.Std())
	if err == nil {
		err = e.err
	}
	if err != nil {
		return nil, nil, err
	}
	gd, rej := g.guards(ctx, rq, srv.Name)
	if rej != nil {
		return nil, nil, errors.New(rej.Error.Message)
	}
	checked := g.checkDefinitions(e, gd, srv, k, rq.snap.Config.MCP.Separator)
	var found []guard.Finding
	var held []bool
	if k == servers.Tools {
		held = g.withheld(ctx, srv, e.items, checked)
	}
	out := make([]jsontext.Value, 0, len(e.items))
	for i, it := range e.items {
		if k == servers.Tools && (!rq.key.AllowsMCPTool(srv.Name, it.Name) || !visible(rq, srv, it)) {
			continue
		}
		c := checked[i]
		found = mergeFindings(found, c.findings)
		if held != nil && held[i] {
			continue
		}
		if !c.blocked {
			out = append(out, c.raw)
		}
	}
	return out, found, nil
}

// checkDefinitions prepares a list's definitions for agents once and
// keeps them with the list: tools whose x-mcp-header annotations are
// broken are left out, the guards (gd, may be nil) inspect the rest, and
// tools and prompts get their <server><sep><name>. Descriptions go into
// the model's prompt like a tool result: instructions planted there
// ("tool poisoning") meet the same guards, and a blocked definition is
// left out.
func (g *Gateway) checkDefinitions(e *listEntry, gd *guarded, srv servers.Server, k servers.Kind, sep string) []checkedItem {
	key := checkKey{sep: sep}
	if gd != nil {
		key.set = gd.set
	}
	if v, ok := e.checked.Load(key); ok {
		return v.([]checkedItem)
	}
	out := make([]checkedItem, len(e.items))
	for i, it := range e.items {
		c := checkedItem{raw: it.Raw}
		if k == servers.Tools {
			c.hash = defHash(it.Raw)
		}
		if k == servers.Tools && !headersValid(srv, e.info, it.Raw) {
			c.blocked = true
		}
		if gd != nil && !c.blocked {
			if res, err := gd.set.InspectValue(it.Raw, guard.ValueOptions{Role: guard.RoleTool, Skip: definitionSkip}, gd.req); err == nil {
				c.raw, c.blocked, c.findings = res.Body, res.Blocked != nil, res.Findings
				if res.Blocked != nil {
					g.opts.Log.Warn("mcp definition withheld by guardrail", "server", srv.Name, "name", it.Name, "guard", res.Blocked.Guard)
				}
			}
		}
		if !c.blocked && (k == servers.Tools || k == servers.Prompts) {
			name, _ := json.Marshal(servers.Qualified(srv.Name, it.Name, sep))
			raw, err := jsonsniff.Set(c.raw, "name", name)
			c.raw, c.blocked = raw, err != nil
		}
		out[i] = c
	}
	v, _ := e.checked.LoadOrStore(key, out)
	return v.([]checkedItem)
}

// definitionSkip are the members of a definition that hold no text a
// model reads as instructions.
var definitionSkip = map[string]bool{
	"name": true, "type": true, "required": true, "format": true, "pattern": true, "enum": true,
	"x-mcp-header": true, "mimeType": true, "_meta": true, "icons": true, "uri": true, "uriTemplate": true,
}

// mergeFindings adds b's findings to a, summing what the same guard
// found of the same kind.
func mergeFindings(a, b []guard.Finding) []guard.Finding {
	for _, f := range b {
		i := slices.IndexFunc(a, func(x guard.Finding) bool {
			return x.Guard == f.Guard && x.Action == f.Action && x.Kind == f.Kind && x.Where == f.Where
		})
		if i < 0 {
			a = append(a, f)
			continue
		}
		a[i].Count += f.Count
		a[i].Saved += f.Saved
	}
	return a
}

// headersValid: a modern HTTP server's tool whose x-mcp-header
// annotations break the rules can't be called correctly, and clients
// must leave such tools out.
func headersValid(srv servers.Server, info upstream.Info, tool []byte) bool {
	if srv.Config.Stdio() || info.Era != mcp.EraModern || !bytes.Contains(tool, []byte("x-mcp-header")) {
		return true
	}
	_, err := mcp.ParamHeaders(member(tool, "inputSchema"))
	return err == nil
}

// member returns obj's raw member name, nil when absent.
func member(obj []byte, name string) jsontext.Value {
	var f [1]jsonsniff.Field
	if jsonsniff.FindInto(obj, f[:], name) != nil || !f[0].Found {
		return nil
	}
	return f[0].Raw(obj)
}

func hasMember(obj []byte, name string) bool { return len(obj) > 0 && member(obj, name) != nil }
