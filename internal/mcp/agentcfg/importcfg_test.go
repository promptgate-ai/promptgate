// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentcfg

import (
	"slices"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

const claudeJSON = `{
  "numStartups": 12,
  "mcpServers": {
    "GitHub": {"type": "http", "url": "https://api.githubcopilot.com/mcp/", "headers": {"Authorization": "Bearer ghp_secret", "X-Trace": "on"}},
    "files": {"type": "stdio", "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "/srv"],
              "env": {"NODE_ENV": "production", "API_KEY": "sk-live", "TOKEN": "${MY_TOKEN}"}},
    "old": {"type": "sse", "url": "https://legacy.example/sse"},
    "gate": {"type": "http", "url": "http://127.0.0.1:7878/mcp", "headers": {"Authorization": "Bearer ${PROMPTGATE_KEY}"}}
  },
  "projects": {
    "/work/app": {"mcpServers": {
      "linear": {"url": "https://user:pw@mcp.linear.app/mcp?api_key=lin_secret&team=core"},
      "files": {"command": "other"},
      "cli": {"command": "tool", "args": ["--token", "tok_secret", "--api-key=k1", "--verbose", "--key=${K}"]}
    }}
  }
}`

func TestParse(t *testing.T) {
	self := func(e Entry) bool { return strings.Contains(e.URL, "127.0.0.1:7878/mcp") }
	got, err := Parse([]byte(claudeJSON), "~/.claude.json", self)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Imported{}
	for _, im := range got {
		by[im.From] = im
	}
	gh := by["GitHub"]
	if gh.Name != "github" || gh.Server.Headers["Authorization"] != "Bearer ${GITHUB_TOKEN}" || gh.Server.Headers["X-Trace"] != "on" ||
		!slices.Equal(gh.Env, []string{"GITHUB_TOKEN"}) {
		t.Errorf("github = %+v", gh)
	}
	files := by["files"]
	if files.Server.Command != "npx" || files.Server.Env["NODE_ENV"] != "production" || files.Server.Env["API_KEY"] != "${API_KEY}" ||
		files.Server.Env["TOKEN"] != "${MY_TOKEN}" || !slices.Equal(files.Env, []string{"API_KEY"}) {
		t.Errorf("files = %+v (the user-level entry wins over a project's)", files)
	}
	if by["old"].Skip == "" || !strings.Contains(by["gate"].Skip, "PromptGate itself") {
		t.Errorf("skips: %q %q", by["old"].Skip, by["gate"].Skip)
	}
	lin := by["linear"]
	if lin.Server.URL != "https://mcp.linear.app/mcp?api_key=${LINEAR_API_KEY}&team=core" || len(lin.Notes) != 1 {
		t.Errorf("linear = %+v", lin)
	}
	cli := by["cli"]
	if !slices.Equal(cli.Server.Args, []string{"--token", "${CLI_TOKEN}", "--api-key=${CLI_API_KEY}", "--verbose", "--key=${K}"}) {
		t.Errorf("args = %v", cli.Server.Args)
	}
	for _, im := range got {
		for _, secret := range []string{"ghp_secret", "sk-live", "lin_secret", "tok_secret", "k1", "pw@"} {
			if strings.Contains(im.Server.URL+strings.Join(im.Server.Args, " ")+mapText(im.Server.Headers)+mapText(im.Server.Env), secret) {
				t.Errorf("%s keeps %q", im.Name, secret)
			}
		}
	}
}

func mapText(m map[string]string) string {
	var b strings.Builder
	for k, v := range m {
		b.WriteString(k + "=" + v + ";")
	}
	return b.String()
}

func TestParseOtherShapes(t *testing.T) {
	vscode := `{"servers": {"Memory Bank": {"type": "stdio", "command": "uvx", "args": ["mem"]}}, "inputs": []}`
	got, err := Parse([]byte(vscode), ".vscode/mcp.json", nil)
	if err != nil || len(got) != 1 || got[0].Name != "memory-bank" || got[0].Server.Command != "uvx" {
		t.Errorf("vscode: %+v %v", got, err)
	}
	if _, err := Parse([]byte(`{"mcpServers": [`), "x.json", nil); err == nil {
		t.Error("broken JSON")
	}
	got, _ = Parse([]byte(`{"mcpServers": {"a": {"args": [1]}, "b": {}}}`), "x.json", nil)
	if len(got) != 2 || got[0].Skip == "" || got[1].Skip == "" {
		t.Errorf("bad entries are skipped with a reason: %+v", got)
	}
	for in, want := range map[string]string{"Endpoint": "endpoint-mcp", "promptgate": "promptgate-mcp", "__": "server",
		"A very long server name that goes on and on": "a-very-long-server-name-that-goe"} {
		if got := ServerName(in); got != want {
			t.Errorf("ServerName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseOAuthAuto(t *testing.T) {
	got, err := Parse([]byte(`{"mcpServers": {"notion": {"type": "http", "url": "https://mcp.notion.com/mcp"}}}`), "x", nil)
	if err != nil || len(got) != 1 {
		t.Fatal(err)
	}
	if im := got[0]; im.Server.OAuth != config.OAuthAuto || len(im.Notes) != 1 || !strings.Contains(im.Notes[0], "oauth connect mcp:notion") {
		t.Errorf("notion = %+v", im)
	}
}
