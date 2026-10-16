// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

func withAliases(c *config.Config) {
	c.Models = map[string]config.Model{
		"fast":   {Provider: "groq", Model: "llama-3.3-70b", System: "Be brief.", Params: map[string]any{"temperature": 0.2, "max_tokens": 300}},
		"claude": {Provider: "anthropic", Model: "claude-sonnet-4-5", System: "You are Claude."},
	}
}

// sent decodes what the upstream received.
func sent(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(f.last().body), &m); err != nil {
		t.Fatalf("upstream body not JSON: %s", f.last().body)
	}
	return m
}

func TestAliasRoutesAndApplies(t *testing.T) {
	f := newFixture(t, withAliases)
	for _, model := range []string{"fast", "promptgate:fast"} {
		res, body := f.do("POST", "/v1/chat/completions", "sk-c",
			`{"model":"`+model+`","temperature":0.9,"messages":[{"role":"user","content":"hi"}]}`,
			ProviderHeader, "openai") // alias wins over the header
		if res.StatusCode != 200 || f.last().provider != "groq" {
			t.Fatalf("%s: %d %s via %s", model, res.StatusCode, body, f.last().provider)
		}
		m := sent(t, f)
		msgs := m["messages"].([]any)
		if m["model"] != "llama-3.3-70b" || m["temperature"] != 0.9 || m["max_tokens"] != 300.0 || len(msgs) != 2 ||
			msgs[0].(map[string]any)["content"] != "Be brief." {
			t.Errorf("%s: upstream body = %v", model, m)
		}
	}
	// A client system prompt is never replaced.
	f.do("POST", "/v1/chat/completions", "sk-c", `{"model":"fast","messages":[{"role":"system","content":"mine"},{"role":"user","content":"hi"}]}`)
	if msgs := sent(t, f)["messages"].([]any); len(msgs) != 2 || msgs[0].(map[string]any)["content"] != "mine" {
		t.Errorf("client system prompt overridden: %v", msgs)
	}
}

func TestAliasSystemSlots(t *testing.T) {
	f := newFixture(t, withAliases)
	f.do("POST", "/v1/responses", "sk-c", `{"model":"fast","input":"hi"}`)
	if m := sent(t, f); m["instructions"] != "Be brief." || m["model"] != "llama-3.3-70b" {
		t.Errorf("responses: %v", m)
	}
	f.do("POST", "/v1/messages", "sk-ant-x", `{"model":"claude","max_tokens":10,"messages":[]}`)
	if m := sent(t, f); m["system"] != "You are Claude." || f.last().provider != "anthropic" {
		t.Errorf("messages: %v via %s", m, f.last().provider)
	}
	f.do("POST", "/v1/embeddings", "sk-c", `{"model":"fast","input":"x"}`)
	if m := sent(t, f); m["instructions"] != nil || m["system"] != nil || m["temperature"] != 0.2 {
		t.Errorf("embeddings get params but no system prompt: %v", m)
	}
}

func TestUnknownExplicitAlias(t *testing.T) {
	f := newFixture(t, withAliases)
	res, body := f.do("POST", "/v1/chat/completions", "sk-c", `{"model":"promptgate:nope"}`)
	if res.StatusCode != 400 || !strings.Contains(body, "unknown model alias") {
		t.Errorf("%d %s", res.StatusCode, body)
	}
}

func TestApplySelectionEdgeCases(t *testing.T) {
	a := &snapshot.Alias{Model: "m", System: "S"}
	sel := selection{model: "m", rewrite: true, alias: a}
	// messages that aren't a list of objects are left alone.
	body := []byte(`{"model":"x","messages":"oops"}`)
	f, _ := jsonsniff.Find(body, "model")
	out, err := applySelection(body, f[0], sel, systemMessages)
	if err != nil || string(out) != `{"model":"m","messages":"oops"}` {
		t.Errorf("odd messages: %s %v", out, err)
	}
	// Developer role counts as a system prompt (OpenAI reasoning models).
	body = []byte(`{"model":"x","messages":[{"role":"developer","content":"d"}]}`)
	f, _ = jsonsniff.Find(body, "model")
	if out, _ := applySelection(body, f[0], sel, systemMessages); strings.Contains(string(out), `"S"`) {
		t.Errorf("developer message must suppress the alias system prompt: %s", out)
	}
	// No messages field: nothing to prepend to.
	body = []byte(`{"model":"x"}`)
	f, _ = jsonsniff.Find(body, "model")
	if out, err := applySelection(body, f[0], sel, systemMessages); err != nil || string(out) != `{"model":"m"}` {
		t.Errorf("no messages: %s %v", out, err)
	}
}
