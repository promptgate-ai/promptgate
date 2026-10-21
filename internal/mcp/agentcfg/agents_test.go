// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentcfg

import (
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

var target = Target{URL: "http://127.0.0.1:7878/mcp", KeyEnv: "PROMPTGATE_KEY", Binary: "/usr/local/bin/promptgate"}

func TestMergeJSON(t *testing.T) {
	cc := Agents["claude-code"]
	out, err := cc.Merge(nil, target, false)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	e := doc.MCPServers["promptgate"]
	if e.Type != "http" || e.URL != target.URL || e.Headers["Authorization"] != "Bearer ${PROMPTGATE_KEY}" {
		t.Errorf("entry = %+v", e)
	}
	existing := []byte(`{"theme": "dark", "mcpServers": {"files": {"command": "npx"}}}`)
	out, err = cc.Merge(existing, target, false)
	if err != nil || !strings.Contains(string(out), `"theme": "dark"`) || !strings.Contains(string(out), `"files"`) ||
		!strings.Contains(string(out), `"promptgate"`) {
		t.Errorf("merge keeps the rest: %s %v", out, err)
	}
	if _, err := cc.Merge(out, target, false); !errors.Is(err, ErrExists) {
		t.Errorf("an existing entry needs force: %v", err)
	}
	if again, err := cc.Merge(out, Target{URL: "http://x/mcp", KeyEnv: "K"}, true); err != nil || !strings.Contains(string(again), "http://x/mcp") ||
		strings.Count(string(again), `"promptgate"`) != 1 {
		t.Errorf("force replaces: %s %v", again, err)
	}
	if _, err := cc.Merge([]byte(`[1]`), target, false); err == nil {
		t.Error("not an object")
	}
	if out, _ := Agents["cursor"].Merge(nil, target, false); !strings.Contains(string(out), "${env:PROMPTGATE_KEY}") {
		t.Errorf("cursor: %s", out)
	}
	desk, _ := Agents["claude-desktop"].Merge(nil, Target{URL: target.URL, KeyEnv: "PROMPTGATE_KEY", Binary: "/bin/pg", Key: "pg_abc"}, false)
	if !strings.Contains(string(desk), `"command": "/bin/pg"`) || !strings.Contains(string(desk), `"PROMPTGATE_KEY": "pg_abc"`) ||
		!strings.Contains(string(desk), `"connect"`) {
		t.Errorf("desktop: %s", desk)
	}
}

func TestMergeTOML(t *testing.T) {
	cx := Agents["codex"]
	cur := []byte("model = \"o4\"\n\n[mcp_servers.files]\ncommand = \"npx\"\n")
	out, err := cx.Merge(cur, target, false)
	want := "model = \"o4\"\n\n[mcp_servers.files]\ncommand = \"npx\"\n\n[mcp_servers.promptgate]\nurl = \"http://127.0.0.1:7878/mcp\"\nbearer_token_env_var = \"PROMPTGATE_KEY\"\n"
	if err != nil || string(out) != want {
		t.Errorf("append:\n%s %v", out, err)
	}
	if _, err := cx.Merge(out, target, false); !errors.Is(err, ErrExists) {
		t.Error("an existing table needs force")
	}
	withTail := []byte("[mcp_servers.promptgate]\nurl = \"old\"\n\n[profiles.x]\nmodel = \"y\"\n")
	out, _ = cx.Merge(withTail, Target{URL: "new", KeyEnv: "K"}, true)
	if string(out) != "[mcp_servers.promptgate]\nurl = \"new\"\nbearer_token_env_var = \"K\"\n\n[profiles.x]\nmodel = \"y\"\n" {
		t.Errorf("replace:\n%s", out)
	}
	if out, _ := cx.Merge(nil, target, false); !strings.HasPrefix(string(out), "[mcp_servers.promptgate]") {
		t.Errorf("new file: %s", out)
	}
}

func TestLocationsAndURL(t *testing.T) {
	for goos, want := range map[string]string{
		"darwin":  "/h/Library/Application Support/Claude/claude_desktop_config.json",
		"linux":   "/h/.config/Claude/claude_desktop_config.json",
		"windows": "C:/AppData/Claude/claude_desktop_config.json",
	} {
		ls := Locations(Env{Home: "/h", Cwd: "/w", GOOS: goos, AppData: "C:/AppData"})
		if got := ls[len(ls)-1].Path; strings.ReplaceAll(got, "\\", "/") != want {
			t.Errorf("%s: %s", goos, got)
		}
	}
	cfg := config.Default()
	if u := GatewayURL(cfg); u != "http://127.0.0.1:7878/mcp" {
		t.Errorf("url = %s", u)
	}
	cfg.Server.Listen, cfg.Surfaces.MCPGateway.Mount = "0.0.0.0:9000", "/tools"
	if u := GatewayURL(cfg); u != "http://127.0.0.1:9000/tools" {
		t.Errorf("wildcard url = %s", u)
	}
}
