// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/event"
)

const baseConfig = `providers:
  openai:
    api_key: sk-secret-provider-key
    base_url: https://user:pass@api.example/v1?token=abc
mcp:
  servers:
    docs:
      url: https://docs.example/mcp?key=hidden
      headers: { Authorization: "Bearer mcp-secret" }
endpoints:
  faq:
    model: openai:gpt-4.1
    description: Answers questions.
    template: "Q: {{ q }}"
    variables:
      q: {type: string}
keys:
  - name: inline
    hash: sha256:` + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + `
limits:
  keys: {"*": 60/m}
budgets:
  total: {daily_usd: 5}
`

func toolNames(t *testing.T, c *Control, write bool) []string {
	var out []string
	for _, def := range c.Tools(write) {
		var d struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(def, &d); err != nil {
			t.Fatal(err)
		}
		out = append(out, d.Name)
	}
	return out
}

func TestToolsByLevel(t *testing.T) {
	e := newEnv(t, baseConfig, logged("openai", "gpt-4.1", "inline", 200))
	read := toolNames(t, e.c, false)
	if !slices.Equal(read, []string{"anomalies", "apis", "audit", "budgets", "config", "endpoints", "keys", "logs", "oauth_connections", "stats",
		"webhook_deliveries", "webhooks"}) {
		t.Errorf("read tools = %v", read)
	}
	if all := toolNames(t, e.c, true); !slices.Contains(all, "key_create") || !slices.Contains(all, "limit_set") || len(all) != 26 {
		t.Errorf("write tools = %v", all)
	}
	if _, err := e.c.Call(context.Background(), Caller{}, false, "key_create", nil); !IsUnknown(err) {
		t.Error("a read key can't call write tools")
	}
	if _, err := e.c.Call(context.Background(), Caller{}, true, "nope", nil); !IsUnknown(err) {
		t.Error("unknown tool")
	}
	// No request log: no log tools, and no audit trail: no writes.
	bare := New(Options{Snapshot: e.c.o.Snapshot, ConfigPath: e.cfgPath})
	if got := toolNames(t, bare, true); !slices.Equal(got, []string{"apis", "config", "endpoints", "keys"}) {
		t.Errorf("without log and audit: %v", got)
	}
}

func TestReadTools(t *testing.T) {
	mcpRow := logged("docs", "search", "inline", 200)
	mcpRow.Surface, mcpRow.Route = event.SurfaceMCP, "tools/call"
	e := newEnv(t, baseConfig, logged("openai", "gpt-4.1", "inline", 200), logged("openai", "gpt-4.1", "inline", 502), mcpRow)
	if out, isErr := e.call("stats", `{"by":"provider"}`); isErr || !strings.Contains(out, `"group":"openai"`) || !strings.Contains(out, `"errors":1`) {
		t.Errorf("stats: %s", out)
	}
	if out, _ := e.call("stats", `{"by":"tool"}`); !strings.Contains(out, `"group":"docs/search"`) {
		t.Errorf("stats by tool: %s", out)
	}
	if out, _ := e.call("logs", `{"status":"5xx","limit":5}`); strings.Count(out, `"id"`) != 1 || !strings.Contains(out, `"status":502`) {
		t.Errorf("logs: %s", out)
	}
	if out, isErr := e.call("logs", `{"limits":5}`); !isErr || !strings.Contains(out, "limits") {
		t.Errorf("a misspelt argument is refused: %s", out)
	}
	if out, isErr := e.call("stats", `{"since":"soon"}`); !isErr || !strings.Contains(out, "duration") {
		t.Errorf("bad since: %s", out)
	}
	if out, _ := e.call("budgets", `{}`); !strings.Contains(out, `"field":"daily_usd"`) {
		t.Errorf("budgets: %s", out)
	}
	if out, isErr := e.call("anomalies", `{}`); isErr || !strings.Contains(out, `"anomalies":[]`) {
		t.Errorf("anomalies: %s", out)
	}
	out, _ := e.call("config", `{}`)
	for _, secret := range []string{"sk-secret", "pass", "token=abc", "mcp-secret", "hidden"} {
		if strings.Contains(out, secret) {
			t.Errorf("config leaks %q: %s", secret, out)
		}
	}
	for _, want := range []string{`"server_key":true`, `"target":"https://docs.example/mcp"`, `"60/m"`, `"daily_usd":5`} {
		if !strings.Contains(out, want) {
			t.Errorf("config lacks %s: %s", want, out)
		}
	}
	if out, _ := e.call("endpoints", `{}`); !strings.Contains(out, `"name":"faq"`) || !strings.Contains(out, `"variables":["q"]`) ||
		!strings.Contains(out, `"mcp_tool":true`) {
		t.Errorf("endpoints: %s", out)
	}
	if out, _ := e.call("keys", `{}`); !strings.Contains(out, `"name":"inline","source":"config"`) || strings.Contains(out, "sha256") {
		t.Errorf("keys: %s", out)
	}
}

// TestEveryToolDescribesItsOutput: the Management API's OpenAPI document
// and MCP's outputSchema need one per tool.
func TestEveryToolDescribesItsOutput(t *testing.T) {
	for name := range all {
		if _, ok := outputs[name]; !ok {
			t.Errorf("%s has no output schema", name)
		}
	}
	for name := range outputs {
		if _, ok := all[name]; !ok {
			t.Errorf("output schema for %s, which isn't a tool", name)
		}
	}
}
