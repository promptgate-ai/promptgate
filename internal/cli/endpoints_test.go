// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func (h *harness) writeConfig(t *testing.T, body string, files map[string]string) {
	t.Helper()
	dir := filepath.Dir(h.configPath())
	if err := os.MkdirAll(filepath.Join(dir, "endpoints"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.configPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, "endpoints", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEndpointsListShow(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("endpoints", "list"); code != 0 || !strings.Contains(h.out.String(), "No endpoints yet") {
		t.Fatalf("empty: %d %s %s", code, h.out, h.err)
	}
	h.writeConfig(t, "endpoints:\n  chat: { model: \"openai:gpt-4o-mini\", system: Be brief., disabled: true }\n",
		map[string]string{"summarize.yaml": `
description: Summarise a support ticket
model: anthropic:claude-haiku-4-5
params: { temperature: 0.2 }
client_params: [max_tokens]
system: You summarise tickets for {{ product }}.
template: "{{ body }}"
variables:
  product: { default: PromptGate }
  body: { type: text, description: The ticket text }
`})
	if code := h.run("endpoints", "list"); code != 0 {
		t.Fatal(h.err)
	}
	out := h.out.String()
	if !regexp.MustCompile(`chat\s+openai:gpt-4o-mini\s+messages\s+[0-9a-f]{12}\s+disabled\s+config`).MatchString(out) ||
		!regexp.MustCompile(`summarize\s+anthropic:claude-haiku-4-5\s+body, product\s+[0-9a-f]{12}\s+active\s+endpoints[/\\]summarize.yaml`).MatchString(out) {
		t.Errorf("list:\n%s", out)
	}
	h.run("endpoints", "list", "--json")
	var rows []endpointRow
	if err := json.Unmarshal(h.out.Bytes(), &rows); err != nil || len(rows) != 2 || rows[1].Variables[0] != "body" {
		t.Errorf("json: %v %s", err, h.out)
	}
	if code := h.run("endpoints", "show", "summarize"); code != 0 {
		t.Fatal(h.err)
	}
	for _, want := range []string{"Summarise a support ticket", "params  temperature=0.2", "clients may set  max_tokens",
		"product", `default "PromptGate"`, "The ticket text", "You summarise tickets for {{ product }}."} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("show lacks %q:\n%s", want, h.out)
		}
	}
	if code := h.run("endpoints", "show", "nope"); code != 1 {
		t.Error("unknown endpoint must fail")
	}
}

func TestValidateCompilesEndpoints(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(t, "endpoints:\n  e: { model: m, template: \"{{ missing }}\", variables: { x: {} } }\n", nil)
	if code := h.run("validate"); code != 1 || !strings.Contains(h.err.String(), "{{ missing }} is not a declared variable") {
		t.Errorf("validate: %d %s", code, h.err)
	}
	if code := h.run("endpoints", "list"); code != 1 {
		t.Error("list must report the broken endpoint")
	}
}

func TestKeysCreateWithEndpoints(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(t, "endpoints:\n  chat: { model: m }\n", nil)
	if code := h.run("keys", "create", "app", "--endpoint", "chat"); code != 0 {
		t.Fatal(h.err)
	}
	h.run("keys", "list")
	if !regexp.MustCompile(`app\s+active\s+all\s+chat\s+all\s+all\s+full\s+none\s+optional`).MatchString(h.out.String()) {
		t.Errorf("list: %s", h.out)
	}
	if code := h.run("keys", "create", "bad", "--endpoint", "nope"); code != 1 || !strings.Contains(h.err.String(), `unknown endpoint "nope"`) {
		t.Errorf("unknown endpoint: %d %s", code, h.err)
	}
}
