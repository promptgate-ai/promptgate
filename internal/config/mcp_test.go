// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
	"time"
)

const mcpServers = `mcp:
  servers:
    github:
      url: https://api.example.com/mcp/
      headers: { Authorization: "Bearer ${GH_TOKEN}" }
      timeout: 30s
      tools: { allow: ["list_*", get_issue], deny: [list_secrets] }
    files:
      command: npx
      args: [-y, "@modelcontextprotocol/server-filesystem", /srv/docs]
      env: { NODE_OPTIONS: --max-old-space-size=256 }
      idle_stop: 10m
`

func TestMCPLoad(t *testing.T) {
	d := Default()
	if d.Surfaces.MCPGateway.Mount != "/mcp" || d.MCP.Separator != "__" || d.MCP.ListTTL != DefaultMCPListTTL ||
		d.MCP.MaxResultBytes != DefaultMCPResultBytes {
		t.Errorf("defaults = %+v %+v", d.Surfaces, d.MCP)
	}
	body := mcpServers + "keys:\n  - name: agent\n    hash: sha256:" + strings.Repeat("a", 64) +
		"\n    mcp: [files, github/get_issue]\nlimits:\n  mcp: { files: 120/m, github/create_issue: 10/h, \"*\": 600/m }\n" +
		"guardrails:\n  secrets: {}\n  mcp:\n    files: { secrets: { action: redact } }\n"
	cfg, _, err := Load(Options{Path: write(t, body), Getenv: env(map[string]string{"GH_TOKEN": "ghp_x"})})
	if err != nil {
		t.Fatal(err)
	}
	gh, files := cfg.MCP.Servers["github"], cfg.MCP.Servers["files"]
	if gh.Headers["Authorization"] != "Bearer ghp_x" || gh.Timeout.Std() != 30*time.Second || gh.Stdio() || gh.Start != "" {
		t.Errorf("github = %+v", gh)
	}
	if !files.Stdio() || files.Start != MCPStartLazy || files.IdleStop.Std() != 10*time.Minute || len(files.Args) != 3 {
		t.Errorf("files = %+v", files)
	}
	if cfg.Keys[0].MCP[1] != "github/get_issue" || cfg.Limits.MCP["github/create_issue"].Requests.N != 10 {
		t.Errorf("keys/limits = %+v %+v", cfg.Keys[0], cfg.Limits.MCP)
	}
	if _, isGuard := cfg.Guardrails.Rules["mcp"]; isGuard || cfg.Guardrails.MCP["files"]["secrets"]["action"] != "redact" {
		t.Errorf("guardrails = %+v", cfg.Guardrails)
	}
}

func TestMCPToolsFilter(t *testing.T) {
	f := MCPTools{Allow: []string{"list_*", "get_issue"}, Deny: []string{"list_secrets"}}
	for tool, want := range map[string]bool{"list_issues": true, "get_issue": true, "list_secrets": false, "delete_repo": false} {
		if f.Allowed(tool) != want {
			t.Errorf("%s: %v", tool, !want)
		}
	}
	if !(MCPTools{}).Allowed("anything") || (MCPTools{Deny: []string{"*"}}).Allowed("x") {
		t.Error("empty allows all, deny * denies all")
	}
	if s, tool := MCPToolRef("github/create_issue"); s != "github" || tool != "create_issue" {
		t.Errorf("ref = %s %s", s, tool)
	}
}

func TestMCPEndpointTools(t *testing.T) {
	cfg, _, err := Load(Options{Path: write(t, "keys:\n  - name: k\n    hash: sha256:"+strings.Repeat("a", 64)+
		"\n    mcp: [endpoint, endpoint/faq]\nendpoints:\n  faq: { model: m, mcp: false }\n  open: { model: m }\n")})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.MCP.EndpointTools() || cfg.Endpoints["faq"].AsTool() || !cfg.Endpoints["open"].AsTool() {
		t.Error("endpoint tools are on unless switched off, per endpoint with mcp: false")
	}
	off := false
	if (MCP{Endpoints: &off}).EndpointTools() || (Endpoint{Disabled: true}).AsTool() {
		t.Error("mcp.endpoints: false and disabled endpoints serve no tools")
	}
}

func TestMCPInvalid(t *testing.T) {
	key := "keys:\n  - name: k\n    hash: sha256:" + strings.Repeat("a", 64) + "\n"
	bad := map[string]string{
		"needs url (remote server) or command":       "mcp:\n  servers:\n    x: {}\n",
		"url and command exclude each other":         "mcp:\n  servers:\n    x: { url: https://a/, command: node }\n",
		"must be an absolute http(s) URL":            "mcp:\n  servers:\n    x: { url: ftp://a/ }\n",
		"are for local programs":                     "mcp:\n  servers:\n    x: { url: https://a/, args: [a] }\n",
		"headers and oauth are for remote servers":   "mcp:\n  servers:\n    x: { command: node, headers: { A: b } }\n",
		`start: "soon" is not one of lazy, eager`:    "mcp:\n  servers:\n    x: { command: node, start: soon }\n",
		"is not a header name":                       "mcp:\n  servers:\n    x: { url: https://a/, headers: { \"A b\": c } }\n",
		"is not a variable name":                     "mcp:\n  servers:\n    x: { command: node, env: { \"A=B\": c } }\n",
		"is not a tool name or pattern":              "mcp:\n  servers:\n    x: { command: node, tools: { allow: [\"[\"] } }\n",
		"name must be lowercase letters":             "mcp:\n  servers:\n    GitHub: { command: node }\n",
		"must not contain the separator":             "mcp:\n  separator: \"-\"\n  servers:\n    a-b: { command: node }\n",
		"mcp.separator":                              "mcp:\n  separator: \"/\"\n",
		"must not be negative":                       "mcp:\n  servers:\n    x: { command: node, timeout: -1s }\n",
		`unknown MCP server "nope"`:                  key + "    mcp: [nope]\n",
		"tool name after / is not valid":             key + "    mcp: [\"x/\"]\nmcp:\n  servers:\n    x: { command: node }\n",
		`limits.mcp.ghost: unknown MCP server`:       "limits:\n  mcp: { ghost: 1/s }\n",
		"must name a server, not a tool":             "mcp:\n  servers:\n    x: { command: node }\nguardrails:\n  mcp:\n    x/t: { secrets: {} }\n",
		"surfaces.mcp_gateway.mount: \"mcp\"":        "surfaces:\n  mcp_gateway: { mount: mcp }\n",
		"overlaps surfaces.ai_gateway.mount":         "surfaces:\n  mcp_gateway: { mount: /gw/mcp }\n",
		`management.mount: "/control" overlaps`:      "surfaces:\n  mcp_gateway: { mount: /control/mcp }\n",
		"overlaps surfaces.mcp_gateway.mount":        "ui:\n  mount: /mcp\n",
		"name the server differently":                "mcp:\n  servers:\n    endpoint: { command: node }\n",
		`is reserved for PromptGate's own tools`:     "mcp:\n  servers:\n    promptgate: { command: node }\n",
		`control: "admin" is not one of`:             key + "    control: admin\n",
		`unknown endpoint "ghost"`:                   key + "    mcp: [endpoint/ghost]\n",
		"limits.mcp.endpoint: endpoint tools follow": "limits:\n  mcp: { endpoint: 1/s }\n",
		"guardrails.mcp.endpoint: endpoint tools":    "guardrails:\n  mcp:\n    endpoint: { secrets: {} }\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", body, err, want)
		}
	}
}
