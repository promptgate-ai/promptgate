// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

func TestToolSearch(t *testing.T) {
	docs, files := newUpstream(t, false), newUpstream(t, true)
	docs.tools = `{"name":"search","description":"Search the documentation","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},` +
		`{"name":"drop","description":"Delete a page","inputSchema":{"type":"object"}}`
	keys := map[string]string{}
	h := newHarness(t, map[string]config.MCPServer{"docs": {URL: docs.URL}, "files": {URL: files.URL}}, func(c *config.Config) {
		c.MCP.ToolSearch = config.ToolSearchOn
		for name, k := range map[string]config.Key{
			"reader":  {Access: map[string]config.AccessLevel{"*": config.AccessRead}},
			"careful": {Approve: config.ClassDelete},
		} {
			p, hash, _ := auth.Generate()
			keys[name] = p
			k.Name, k.Hash = name, hash
			c.Keys = append(c.Keys, k)
		}
	})
	find := func(key, query string) []string {
		t.Helper()
		a := h.modern(key, "tools/call", `{"name":"promptgate__find_tools","arguments":{"query":"`+query+`"}}`)
		var r struct {
			Structured struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"structuredContent"`
		}
		if a.msg == nil || json.Unmarshal(a.msg.Result, &r) != nil {
			t.Fatalf("find_tools: %s", a.body)
		}
		var out []string
		for _, x := range r.Structured.Tools {
			out = append(out, x.Name)
		}
		return out
	}
	callFound := func(key, name, extra string) answer {
		return h.modern(key, "tools/call", `{"name":"promptgate__call_tool","arguments":{"name":"`+name+`","arguments":{"q":"x"}}`+extra+`}`)
	}
	if got := names(t, h.modern(h.full, "tools/list", ""), "tools", "name"); !slices.Equal(got, []string{"promptgate__find_tools", "promptgate__call_tool"}) {
		t.Errorf("list: %v", got)
	}
	if got := find(h.full, "search docs"); len(got) == 0 || got[0] != "docs__search" {
		t.Errorf("find search docs: %v", got)
	}
	// What a key may not see, it doesn't find either.
	if got := find(h.narrow, "hang delete search"); !slices.Equal(got, []string{"docs__search"}) {
		t.Errorf("narrow finds %v", got)
	}
	if got := find(keys["reader"], "delete page"); slices.Contains(got, "docs__drop") {
		t.Errorf("reader finds %v", got)
	}
	if a := callFound(h.full, "docs__search", ""); a.msg == nil || a.msg.Kind() != mcp.KindResult || !strings.Contains(docs.seen(mcp.MethodToolsCall), `"name":"search"`) ||
		!strings.Contains(docs.seen(mcp.MethodToolsCall), `"q":"x"`) {
		t.Errorf("call_tool: %s / %s", a.body, docs.seen(mcp.MethodToolsCall))
	}
	// Every check of a direct call holds: allowlists, access levels, approvals.
	if a := callFound(h.narrow, "files__hang", ""); !strings.Contains(a.body, "Unknown tool: files__hang") {
		t.Errorf("allowlist: %s", a.body)
	}
	if a := callFound(keys["reader"], "docs__drop", ""); errCode(a) != codeAccessDenied {
		t.Errorf("access: %s", a.body)
	}
	caps := `,"_meta":{"io.modelcontextprotocol/protocolVersion":"` + mcp.LatestModern + `","io.modelcontextprotocol/clientCapabilities":{"elicitation":{}}}`
	a := h.post(keys["careful"], modernBody(`{"name":"promptgate__call_tool","arguments":{"name":"docs__drop","arguments":{"q":"x"}}`+caps+`}`), modernHeaders("promptgate__call_tool"))
	var q struct {
		ResultType   string `json:"resultType"`
		RequestState string `json:"requestState"`
	}
	if a.msg == nil || json.Unmarshal(a.msg.Result, &q) != nil || q.ResultType != "input_required" {
		t.Fatalf("approval asked: %s", a.body)
	}
	a = h.post(keys["careful"], modernBody(`{"name":"promptgate__call_tool","arguments":{"name":"docs__drop","arguments":{"q":"x"}},`+
		`"inputResponses":{"promptgate_approval":{"action":"accept"}},"requestState":"`+q.RequestState+`"`+caps+`}`), modernHeaders("promptgate__call_tool"))
	if a.msg == nil || a.msg.Kind() != mcp.KindResult || !strings.Contains(docs.seen(mcp.MethodToolsCall), `"name":"drop"`) {
		t.Errorf("approved through call_tool: %s", a.body)
	}
	if a := callFound(h.full, "promptgate__call_tool", ""); !strings.Contains(a.body, "Unknown tool") {
		t.Errorf("call_tool calling itself: %s", a.body)
	}
	// The log names the tool that ran, not call_tool.
	ran := false
	for _, e := range h.logged() {
		ran = ran || e.Provider == "docs" && e.Model == "drop"
	}
	if !ran {
		t.Error("log rows name the tool call_tool ran")
	}
}

func modernBody(params string) string {
	return `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":` + params + `}`
}

func modernHeaders(name string) map[string][]string {
	return map[string][]string{"Mcp-Protocol-Version": {mcp.LatestModern}, "Mcp-Method": {"tools/call"}, "Mcp-Name": {name}}
}

func TestToolSearchModes(t *testing.T) {
	many := newUpstream(t, false)
	var defs []string
	for i := range config.ToolSearchMin + 1 {
		defs = append(defs, fmt.Sprintf(`{"name":"t%d","inputSchema":{"type":"object"}}`, i))
	}
	many.tools = strings.Join(defs, ",")
	for mode, want := range map[string]int{config.ToolSearchAuto: 2, config.ToolSearchOff: config.ToolSearchMin + 1, "": config.ToolSearchMin + 1} {
		h := newHarness(t, map[string]config.MCPServer{"many": {URL: many.URL}}, func(c *config.Config) { c.MCP.ToolSearch = mode })
		if got := names(t, h.modern(h.full, "tools/list", ""), "tools", "name"); len(got) != want {
			t.Errorf("%q lists %d tools, want %d", mode, len(got), want)
		}
		a := h.modern(h.full, "tools/call", `{"name":"promptgate__find_tools","arguments":{"query":"t1"}}`)
		if found := a.msg != nil && a.msg.Kind() == mcp.KindResult; found != (mode == config.ToolSearchAuto) {
			t.Errorf("%q: find_tools there: %v %s", mode, found, a.body)
		}
	}
	few := newUpstream(t, false)
	h := newHarness(t, map[string]config.MCPServer{"few": {URL: few.URL}}, func(c *config.Config) { c.MCP.ToolSearch = config.ToolSearchAuto })
	if got := names(t, h.modern(h.full, "tools/list", ""), "tools", "name"); len(got) != 3 {
		t.Errorf("auto with 3 tools lists %v", got)
	}
}

func TestScore(t *testing.T) {
	if !(score(words("create issue"), "github__create_issue", "") > score(words("create issue"), "linear__create_comment", "Comment on an issue")) {
		t.Error("whole words of the name first")
	}
	if score(words("weather"), "x__y", "Fetch the weather") != 1 || score(words("weather"), "x__y", "nothing") != 0 {
		t.Error("description")
	}
}
