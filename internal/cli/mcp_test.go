// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// mcpServer is a minimal modern MCP server with two tools.
func mcpServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m, e := mcp.Decode(b)
		if e != nil {
			http.Error(w, "bad", 400)
			return
		}
		var res *mcp.Message
		switch m.Method {
		case mcp.MethodDiscover:
			res, _ = mcp.NewResult(m.ID, jsontext.Value(`{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}}}`))
		case mcp.MethodToolsList:
			res, _ = mcp.NewResult(m.ID, jsontext.Value(`{"tools":[`+
				`{"name":"search","description":"Search the docs.\nSecond line.","inputSchema":{"type":"object"}},`+
				`{"name":"delete_all","description":"Wipe","inputSchema":{"type":"object"}}]}`))
		case mcp.MethodToolsCall:
			var p mcp.CallParams
			_ = json.Unmarshal(m.Params, &p)
			res, _ = mcp.NewResult(m.ID, map[string]any{"isError": p.Name == "delete_all",
				"content": []map[string]any{{"type": "text", "text": "ran " + p.Name + " " + string(p.Arguments)}, {"type": "image", "mimeType": "image/png"}}})
		default:
			res = mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found"))
		}
		out, _ := res.Encode()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestMCPCommands(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("mcp", "servers"); code != 0 || !strings.Contains(h.out.String(), "No MCP servers configured") {
		t.Fatalf("empty: %d %s %s", code, h.out, h.err)
	}
	h.writeConfig(t, "mcp:\n  servers:\n    docs:\n      url: "+mcpServer(t)+"\n      tools: { deny: [delete_*] }\n"+
		"    old:\n      url: http://127.0.0.1:1/mcp\n      disabled: true\n", nil)
	if code := h.run("mcp", "servers"); code != 0 {
		t.Fatalf("servers: %d %s", code, h.err)
	}
	out := h.out.String()
	for _, want := range []string{"docs", "http", "ok", "2026-07-28 (modern)", "old", "disabled"} {
		if !strings.Contains(out, want) {
			t.Errorf("servers lacks %q:\n%s", want, out)
		}
	}
	if code := h.run("mcp", "tools"); code != 0 || !strings.Contains(h.out.String(), "docs__search  Search the docs.") ||
		strings.Contains(h.out.String(), "delete_all") || strings.Contains(h.out.String(), "Second line") {
		t.Errorf("tools: %d\n%s%s", code, h.out, h.err)
	}
	h.run("mcp", "tools", "docs", "--json")
	var tools []struct {
		Name, Server, Tool string
		Definition         map[string]any
	}
	if err := json.Unmarshal(h.out.Bytes(), &tools); err != nil || len(tools) != 1 || tools[0].Name != "docs__search" ||
		tools[0].Definition["inputSchema"] == nil {
		t.Errorf("tools --json = %s (%v)", h.out, err)
	}
	if code := h.run("mcp", "tools", "nope"); code == 0 || !strings.Contains(h.err.String(), `no MCP server "nope"`) {
		t.Errorf("unknown server: %d %s", code, h.err)
	}
}

func TestMCPServersFailure(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(t, "mcp:\n  servers:\n    gone:\n      url: http://127.0.0.1:1/mcp\n", nil)
	if code := h.run("mcp", "servers", "--timeout", "2s"); code == 0 || !strings.Contains(h.out.String(), "error:") ||
		!strings.Contains(h.err.String(), "1 of 1 MCP servers failed") {
		t.Errorf("failing server: %d %s %s", code, h.out, h.err)
	}
	h.run("mcp", "servers", "--json", "--timeout", "2s")
	if !strings.Contains(h.out.String(), `"status":"error"`) {
		t.Errorf("json = %s", h.out)
	}
}

func TestStartServesMCP(t *testing.T) {
	old := watchInterval
	watchInterval = 20 * time.Millisecond
	t.Cleanup(func() { watchInterval = old })
	plain, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	mcpCfg := "keys:\n  - name: agent\n    hash: " + hash + "\nmcp:\n  servers:\n    docs:\n      url: " + mcpServer(t) + "\n"
	g := startGateway(t, mcpCfg)
	defer func() {
		if err := g.stop(); err != nil {
			t.Errorf("start returned %v", err)
		}
	}()
	if !strings.Contains(g.out.String(), "/mcp (1 servers)") {
		t.Errorf("banner lacks the MCP gateway:\n%s", g.out)
	}
	post := func(body, session string) (*http.Response, string) {
		req, _ := http.NewRequest("POST", "http://"+g.addr+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain)
		if session != "" {
			req.Header.Set(mcp.HeaderSessionID, session)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	res, body := post(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, "")
	sid := res.Header.Get(mcp.HeaderSessionID)
	if res.StatusCode != 200 || sid == "" {
		t.Fatalf("initialize: %d %s", res.StatusCode, body)
	}
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if _, body := post(list, sid); !strings.Contains(body, "docs__search") || !strings.Contains(body, "docs__delete_all") {
		t.Errorf("tools/list: %s", body)
	}
	// A reload applies the server's new tools filter.
	b, _ := os.ReadFile(g.cfgPath)
	if err := os.WriteFile(g.cfgPath, append(b, "      tools: { deny: [delete_*] }\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		_, body := post(list, sid)
		return strings.Contains(body, "docs__search") && !strings.Contains(body, "delete_all")
	})
}

func TestMCPCall(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(t, "mcp:\n  servers:\n    docs:\n      url: "+mcpServer(t)+"\n      tools: { deny: [hidden] }\n"+
		"    off:\n      url: http://127.0.0.1:1/mcp\n      disabled: true\n", nil)
	if code := h.run("mcp", "call", "docs__search", "--args", `{"q": "x"}`); code != 0 ||
		h.out.String() != "ran search {\"q\":\"x\"}\n[image image/png]\n" {
		t.Errorf("call: %d %q %s", code, h.out, h.err)
	}
	if code := h.run("mcp", "call", "docs__search", "--json"); code != 0 || !strings.Contains(h.out.String(), `"content": [`) {
		t.Errorf("--json: %d %s", code, h.out)
	}
	for args, want := range map[string]string{
		"docs__delete_all":           "the tool reported an error",
		"docs__hidden":               "Unknown tool: docs__hidden",
		"search":                     "is not <server>__<tool>",
		"nope__x":                    `no MCP server "nope"`,
		"off__x":                     "disabled",
		"docs__search --args [1]":    "--args must be a JSON object",
		"docs__search --args {oops}": "--args must be a JSON object",
	} {
		if code := h.run(append([]string{"mcp", "call"}, strings.Fields(args)...)...); code == 0 || !strings.Contains(h.err.String(), want) {
			t.Errorf("%s: %d %s", args, code, h.err)
		}
	}
}

func TestMCPProgressLine(t *testing.T) {
	h := newHarness(t, nil)
	for _, params := range []string{`{"progressToken":"cli","progress":1,"total":4,"message":"Reading\nmore"}`, `{"progress":2}`} {
		n, _ := mcp.NewNotification(mcp.MethodProgress, jsontext.Value(params))
		h.app.progress(n)
	}
	n, _ := mcp.NewNotification("notifications/message", jsontext.Value(`{"level":"info"}`))
	h.app.progress(n)
	if got := h.err.String(); got != "progress 1/4  Reading\nprogress 2\n" {
		t.Errorf("progress = %q", got)
	}
}
