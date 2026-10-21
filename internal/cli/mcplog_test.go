// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

func TestMCPRequestsInLogsAndStats(t *testing.T) {
	plain, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "keys:\n  - name: agent\n    hash: "+hash+"\nmcp:\n  servers:\n    docs:\n      url: "+mcpServer(t)+"\n"+
		"limits:\n  mcp:\n    docs/delete_all: 1/h\n")
	send := func(body, session string) string {
		req, _ := http.NewRequest("POST", "http://"+addr+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set(mcp.HeaderSessionID, session)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if session == "" {
			return res.Header.Get(mcp.HeaderSessionID)
		}
		return string(b)
	}
	sid := send(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, "")
	send(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, sid)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"docs__search"}}`, sid)
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"docs__delete_all"}}`, sid)
	if body := send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"docs__delete_all"}}`, sid); !strings.Contains(body, "rate limit exceeded for MCP tool docs/delete_all") {
		t.Errorf("limits.mcp: %s", body)
	}
	stop()

	if code := h.run("logs", "--surface", "mcp", "--json"); code != 0 {
		t.Fatalf("logs: %s", h.err)
	}
	var rows []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(h.out.String()), "\n") {
		var r map[string]any
		_ = json.Unmarshal([]byte(line), &r)
		rows = append(rows, r)
	}
	if len(rows) != 4 || rows[1]["provider"] != "docs" || rows[1]["model"] != "search" || rows[1]["surface"] != "mcp" ||
		rows[2]["error"] != "the tool reported an error" || rows[3]["status"] != float64(429) || rows[0]["route"] != "tools/list" {
		t.Errorf("mcp rows:\n%s", h.out)
	}
	if h.run("logs", "--surface", "ai"); strings.TrimSpace(h.out.String()) != "" {
		t.Errorf("no model requests were sent: %s", h.out)
	}
	if h.run("logs", "--surface", "mcp"); !strings.Contains(h.out.String(), "docs  search") || !strings.Contains(h.out.String(), "mcp") {
		t.Errorf("text rows:\n%s", h.out)
	}
	if code := h.run("stats", "--by", "tool"); code != 0 || !strings.Contains(h.out.String(), "docs/delete_all") ||
		!strings.Contains(h.out.String(), "tools/list") || strings.Contains(h.out.String(), "TOKENS") {
		t.Errorf("stats --by tool: %d\n%s%s", code, h.out, h.err)
	}
	if h.run("stats"); !strings.Contains(h.out.String(), "No requests") {
		t.Errorf("model stats must not count MCP requests:\n%s", h.out)
	}
	if code := h.run("stats", "--surface", "mcp", "--json"); code != 0 || !strings.Contains(h.out.String(), `"requests":4`) {
		t.Errorf("stats --surface mcp: %s", h.out)
	}
	if code := h.run("stats", "--surface", "web"); code == 0 {
		t.Error("unknown surface must fail")
	}
}

func TestEndpointToolsEndToEnd(t *testing.T) {
	plain, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-test"})
	cfg := "keys:\n  - name: agent\n    hash: " + hash + "\nendpoints:\n  ask:\n    model: openai:mock-1\n    description: Ask a question.\n" +
		"    template: \"Q: {{ q }}\"\n    variables:\n      q: {type: string}\n"
	addr, stop := gateway(t, h, cfg)
	post := func(body string) string {
		req, _ := http.NewRequest("POST", "http://"+addr+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain)
		hdr := http.Header{}
		m, _ := mcp.Decode([]byte(body))
		mcp.SetHeaders(hdr, m, mcp.LatestModern)
		for k, v := range hdr {
			req.Header[k] = v
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	if body := post(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta + `}}`); !strings.Contains(body, `"name":"endpoint__ask"`) ||
		!strings.Contains(body, "Ask a question.") {
		t.Errorf("tools/list: %s", body)
	}
	body := post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"endpoint__ask","arguments":{"q":"why?"},` + meta + `}}`)
	if !strings.Contains(body, `"type":"text"`) || strings.Contains(body, "isError") {
		t.Errorf("tools/call: %s", body)
	}
	stop()
	h.run("logs", "--json")
	out := h.out.String()
	if !strings.Contains(out, `"endpoint":"ask"`) || !strings.Contains(out, `"surface":"ai"`) ||
		!strings.Contains(out, `"provider":"endpoint","model":"ask"`) {
		t.Errorf("one row for the model request, one for the tool call:\n%s", out)
	}
	if code := h.run("mcp", "tools", "endpoint"); code != 0 || !strings.Contains(h.out.String(), "endpoint__ask  Ask a question.") {
		t.Errorf("mcp tools endpoint: %d %s %s", code, h.out, h.err)
	}
	if code := h.run("mcp", "call", "endpoint__ask", "--args", `{"q":"why?"}`); code != 0 || strings.TrimSpace(h.out.String()) == "" {
		t.Errorf("mcp call endpoint__ask: %d %q %s", code, h.out, h.err)
	}
	if code := h.run("mcp", "call", "endpoint__ask", "--args", `{}`); code == 0 || !strings.Contains(h.out.String()+h.err.String(), "q") {
		t.Errorf("missing variable: %d %s %s", code, h.out, h.err)
	}
}
