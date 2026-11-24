// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentcfg

import (
	"path/filepath"
	"strings"
	"testing"
)

const gw = "http://127.0.0.1:7878"

func TestClaudeBaseURL(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"no file":     {"", "{\n  \"env\": {\n    \"ANTHROPIC_BASE_URL\": \"http://127.0.0.1:7878\"\n  }\n}\n"},
		"no env":      {`{"model":"opus","permissions":{"allow":["Bash(ls)"]}}`, "{\n  \"env\": {\n    \"ANTHROPIC_BASE_URL\": \"http://127.0.0.1:7878\"\n  },\n  \"model\": \"opus\",\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls)\"\n    ]\n  }\n}\n"},
		"env kept":    {`{"env":{"DEBUG":"1","ANTHROPIC_BASE_URL":"http://old"}}`, "{\n  \"env\": {\n    \"DEBUG\": \"1\",\n    \"ANTHROPIC_BASE_URL\": \"http://127.0.0.1:7878\"\n  }\n}\n"},
		"no escaping": {`{"statusLine":"a<b&c"}`, "{\n  \"env\": {\n    \"ANTHROPIC_BASE_URL\": \"http://127.0.0.1:7878\"\n  },\n  \"statusLine\": \"a<b&c\"\n}\n"},
	} {
		got, err := setClaudeBaseURL([]byte(tc.in), gw)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: got %q, %v\nwant %q", name, got, err, tc.want)
		}
	}
	for _, bad := range []string{`[1]`, `{"env":"x"}`, `{"env":`} {
		if _, err := setClaudeBaseURL([]byte(bad), gw); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func TestClaudeUnsetOnlyRemovesOurURL(t *testing.T) {
	set, _ := setClaudeBaseURL([]byte(`{"env":{"DEBUG":"1"}}`), gw)
	out, changed, err := unsetClaudeBaseURL(set, gw)
	if err != nil || !changed || strings.Contains(string(out), "ANTHROPIC_BASE_URL") || !strings.Contains(string(out), `"DEBUG": "1"`) {
		t.Errorf("unset = %s, %v, %v", out, changed, err)
	}
	theirs := []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://corp-proxy"}}`)
	if out, changed, err := unsetClaudeBaseURL(theirs, gw); changed || err != nil || string(out) != string(theirs) {
		t.Errorf("someone else's URL was touched: %s, %v, %v", out, changed, err)
	}
	if _, changed, err := unsetClaudeBaseURL(nil, gw); changed || err != nil {
		t.Errorf("no file: %v, %v", changed, err)
	}
}

const codexWant = `model_provider = "promptgate"

[model_providers.promptgate]
name = "PromptGate"
base_url = "http://127.0.0.1:7878/v1"
env_key = "OPENAI_API_KEY"
wire_api = "responses"
`

func TestCodexBaseURL(t *testing.T) {
	got, err := setCodexBaseURL(nil, gw)
	if err != nil || string(got) != codexWant {
		t.Fatalf("empty file:\n%s", got)
	}
	in := "model = \"gpt-5\"\nmodel_provider = \"openai\"\n\n[mcp_servers.x]\nurl = \"u\"\n"
	got, _ = setCodexBaseURL([]byte(in), gw)
	want := "model = \"gpt-5\"\nmodel_provider = \"promptgate\"\n\n[mcp_servers.x]\nurl = \"u\"\n\n" + codexWant[strings.Index(codexWant, "[model"):]
	if string(got) != want {
		t.Errorf("existing file:\n%s\nwant:\n%s", got, want)
	}
	again, _ := setCodexBaseURL(got, "http://127.0.0.1:9999")
	if strings.Count(string(again), "[model_providers.promptgate]") != 1 || !strings.Contains(string(again), "127.0.0.1:9999/v1") ||
		strings.Count(string(again), "model_provider =") != 1 {
		t.Errorf("set twice:\n%s", again)
	}
	back, changed, err := unsetCodexBaseURL(got, gw)
	if err != nil || !changed || string(back) != "model = \"gpt-5\"\n\n[mcp_servers.x]\nurl = \"u\"\n" {
		t.Errorf("unset:\n%q %v %v", back, changed, err)
	}
	if _, changed, _ := unsetCodexBaseURL(got, "http://elsewhere"); changed {
		t.Error("removed a provider pointing elsewhere")
	}
}

func TestRoutesHonourConfigDirs(t *testing.T) {
	j := filepath.Join
	e := Env{Home: "h"}
	if Routes[0].Path(e) != j("h", ".claude", "settings.json") || Routes[1].Path(e) != j("h", ".codex", "config.toml") {
		t.Errorf("defaults: %s %s", Routes[0].Path(e), Routes[1].Path(e))
	}
	e.ClaudeDir, e.CodexDir = "c", "x"
	if Routes[0].Path(e) != j("c", "settings.json") || Routes[1].Path(e) != j("x", "config.toml") || Agents["codex"].Path(e, false) != j("x", "config.toml") {
		t.Errorf("overrides: %s %s", Routes[0].Path(e), Routes[1].Path(e))
	}
	if RouteNames()[0] != "claude-code" || RouteNames()[1] != "codex" {
		t.Errorf("names = %v", RouteNames())
	}
}
