// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// TestConformance runs the official reference server
// (@modelcontextprotocol/server-everything) behind the gateway as a
// local program and talks to it in both eras. It needs npx and the
// network; CI runs it in platforms.yml with PG_MCP_CONFORMANCE=1.
func TestConformance(t *testing.T) {
	if os.Getenv("PG_MCP_CONFORMANCE") != "1" {
		t.Skip("set PG_MCP_CONFORMANCE=1 (needs npx) to run against the reference server")
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not found")
	}
	pkg := os.Getenv("PG_MCP_EVERYTHING")
	if pkg == "" {
		pkg = "@modelcontextprotocol/server-everything"
	}
	h := newHarness(t, map[string]config.MCPServer{
		"ref": {Command: "npx", Args: []string{"-y", pkg}, Timeout: config.Duration(3 * time.Minute)},
	})
	a := h.modern(h.full, "tools/list", "")
	tools := names(t, a, "tools", "name")
	t.Logf("reference tools: %v", tools)
	if len(tools) == 0 || !strings.HasPrefix(tools[0], "ref__") {
		t.Fatalf("tools/list: %s", a.body)
	}
	has := func(name string) bool {
		for _, n := range tools {
			if n == "ref__"+name {
				return true
			}
		}
		return false
	}
	if has("echo") {
		a = h.modern(h.full, "tools/call", `{"name":"ref__echo","arguments":{"message":"conformance ✓"}}`)
		if a.msg == nil || a.msg.Kind() != mcp.KindResult || !strings.Contains(a.body, "conformance ✓") {
			t.Errorf("echo (modern agent): %s", a.body)
		}
		sid := h.initialize(h.full, mcp.Version20250618)
		a = h.legacy(h.full, sid, "tools/call", `{"name":"ref__echo","arguments":{"message":"legacy ✓"}}`)
		if !strings.Contains(a.body, "legacy ✓") {
			t.Errorf("echo (legacy agent): %s", a.body)
		}
	}
	for _, long := range []string{"longRunningOperation", "trigger-long-running-operation"} {
		if !has(long) {
			continue
		}
		sid := h.initialize(h.full, mcp.Version20250618)
		a = h.legacy(h.full, sid, "tools/call", `{"name":"ref__`+long+`","arguments":{"duration":1,"steps":3},"_meta":{"progressToken":"conf"}}`)
		if !strings.Contains(a.body, `"method":"notifications/progress"`) || !strings.Contains(a.body, `"progressToken":"conf"`) {
			t.Errorf("progress through the gateway: %s", a.body)
		}
	}
	if prompts := names(t, h.modern(h.full, "prompts/list", ""), "prompts", "name"); len(prompts) > 0 {
		a = h.modern(h.full, "prompts/get", `{"name":"`+prompts[0]+`"}`)
		if a.msg == nil || a.msg.Kind() != mcp.KindResult {
			t.Logf("prompts/get %s: %s (it may need arguments)", prompts[0], a.body)
		}
	}
	a = h.modern(h.full, "resources/list", "")
	var res struct {
		Resources []struct {
			URI string `json:"uri"`
		} `json:"resources"`
	}
	_ = json.Unmarshal(a.msg.Result, &res)
	if len(res.Resources) > 0 {
		uri, _ := json.Marshal(res.Resources[0].URI)
		a = h.modern(h.full, "resources/read", `{"uri":`+string(jsontext.Value(uri))+`}`)
		if a.msg == nil || a.msg.Kind() != mcp.KindResult || !strings.Contains(a.body, "contents") {
			t.Errorf("resources/read: %s", a.body)
		}
	}
}
