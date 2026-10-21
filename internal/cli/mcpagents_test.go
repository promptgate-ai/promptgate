// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestMCPImport(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(t, "mcp:\n  servers:\n    linear: { url: \"https://mcp.linear.app/mcp\" }\n", nil)
	agentFile := filepath.Join(h.home, "claude.json")
	if err := os.WriteFile(agentFile, []byte(`{"mcpServers": {
		"GitHub": {"type": "http", "url": "https://api.githubcopilot.com/mcp/", "headers": {"Authorization": "Bearer ghp_secret"}},
		"linear": {"url": "https://other.example/mcp"},
		"self": {"type": "http", "url": "http://localhost:7878/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := h.run("mcp", "import", agentFile); code != 0 {
		t.Fatal(h.err)
	}
	out := h.out.String()
	for _, want := range []string{"github  GitHub", "imported", "skipped: mcp.servers has a server of that name", "PromptGate itself",
		"Authorization: Bearer ${GITHUB_TOKEN}", "GITHUB_TOKEN", "--pass-env"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ghp_secret") {
		t.Error("the secret is printed")
	}
	before, _ := os.ReadFile(h.configPath())
	if strings.Contains(string(before), "github") {
		t.Error("without --write nothing is written")
	}
	if code := h.run("mcp", "import", agentFile, "--write"); code != 0 {
		t.Fatal(h.err)
	}
	l, err := h.app.load()
	if err != nil {
		t.Fatal(err)
	}
	if s := l.cfg.MCP.Servers["github"]; s.URL != "https://api.githubcopilot.com/mcp/" || l.cfg.MCP.Servers["linear"].URL != "https://mcp.linear.app/mcp" {
		t.Errorf("servers = %+v", l.cfg.MCP.Servers)
	}
	if raw, _ := os.ReadFile(h.configPath()); !strings.Contains(string(raw), "${GITHUB_TOKEN}") || strings.Contains(string(raw), "ghp_") {
		t.Errorf("config:\n%s", raw)
	}
	h.run("mcp", "import", agentFile, "--force", "--write")
	if l, _ := h.app.load(); l.cfg.MCP.Servers["linear"].URL != "https://other.example/mcp" {
		t.Error("--force replaces a server of the same name")
	}
	if code := h.run("mcp", "import", filepath.Join(h.home, "missing.json")); code == 0 {
		t.Error("a named file must exist")
	}
}

func TestMCPSetup(t *testing.T) {
	h := newHarness(t, nil)
	h.app.Executable = func() (string, error) { return "/opt/bin/promptgate", nil }
	if code := h.run("mcp", "setup", "claude-code"); code != 0 || !strings.Contains(h.out.String(), `"url":"http://127.0.0.1:7878/mcp"`) ||
		!strings.Contains(h.out.String(), "Bearer ${PROMPTGATE_KEY}") {
		t.Errorf("show: %d %s %s", code, h.out, h.err)
	}
	if code := h.run("mcp", "setup", "codex", "--write"); code != 0 {
		t.Fatal(h.err)
	}
	toml, _ := os.ReadFile(filepath.Join(h.home, ".codex", "config.toml"))
	if !strings.Contains(string(toml), `bearer_token_env_var = "PROMPTGATE_KEY"`) {
		t.Errorf("codex:\n%s", toml)
	}
	if code := h.run("mcp", "setup", "codex", "--write"); code == 0 || !strings.Contains(h.err.String(), "--force") {
		t.Errorf("twice: %d %s", code, h.err)
	}
	if code := h.run("mcp", "setup", "claude-code", "--global", "--write", "--create-key", "claude", "--url", "http://gw:9/mcp"); code != 0 {
		t.Fatal(h.err)
	}
	cc, _ := os.ReadFile(filepath.Join(h.home, ".claude.json"))
	if !strings.Contains(string(cc), "http://gw:9/mcp") || !strings.Contains(h.out.String(), "export PROMPTGATE_KEY=pg_") {
		t.Errorf("claude-code:\n%s\n%s", cc, h.out)
	}
	keys, _ := config.LoadKeysFile(filepath.Join(filepath.Dir(h.configPath()), "keys.yaml"))
	if len(keys) != 1 || keys[0].Name != "claude" {
		t.Errorf("--create-key: %+v", keys)
	}
	if code := h.run("mcp", "setup", "claude-desktop"); code != 0 || !strings.Contains(h.out.String(), `"command":"/opt/bin/promptgate"`) ||
		!strings.Contains(h.out.String(), "can't read variables") {
		t.Errorf("desktop: %s %s", h.out, h.err)
	}
	if code := h.run("mcp", "setup", "vim"); code == 0 || !strings.Contains(h.err.String(), "unknown agent") {
		t.Errorf("unknown agent: %s", h.err)
	}
}

func TestMCPConnectEndToEnd(t *testing.T) {
	plain, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "keys:\n  - name: desk\n    hash: "+hash+"\n    control: read\n")
	defer stop()
	agent := newHarness(t, map[string]string{"PROMPTGATE_KEY": plain})
	agent.app.In = strings.NewReader(
		`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"desktop","version":"1"}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
			`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
	if code := agent.run("mcp", "connect", "--url", "http://"+addr+"/mcp"); code != 0 {
		t.Fatal(agent.err)
	}
	lines := strings.Split(strings.TrimSpace(agent.out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"protocolVersion":"2025-06-18"`) || !strings.Contains(lines[1], "promptgate__stats") {
		t.Errorf("stdout:\n%s", agent.out)
	}
	nokey := newHarness(t, nil)
	if code := nokey.run("mcp", "connect"); code == 0 || !strings.Contains(nokey.err.String(), "no pg_ key in PROMPTGATE_KEY") {
		t.Errorf("without a key: %s", nokey.err)
	}
}
