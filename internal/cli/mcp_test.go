// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
