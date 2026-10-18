// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestGuardrailsYAML(t *testing.T) {
	path := write(t, `models:
  fast: {provider: groq, model: llama}
guardrails:
  secrets: {action: block}
  pii: {}
  keywords:
    words: [a, b]
  models:
    fast: {pii: {action: log}}
  keys:
    ci: {secrets: {enabled: false}}
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Guardrails
	if len(g.Rules) != 3 || g.Rules["secrets"]["action"] != "block" || g.Rules["pii"] == nil ||
		!reflect.DeepEqual(g.Rules["keywords"]["words"], []any{"a", "b"}) {
		t.Errorf("rules = %#v", g.Rules)
	}
	if g.Models["fast"]["pii"]["action"] != "log" || g.Keys["ci"]["secrets"]["enabled"] != false || g.IsZero() {
		t.Errorf("overrides = %#v %#v", g.Models, g.Keys)
	}
	if !(Guardrails{}).IsZero() || (Guardrails{Keys: map[string]GuardRules{"k": {}}}).IsZero() {
		t.Error("IsZero")
	}
}

func TestGuardrailsInvalid(t *testing.T) {
	bad := map[string]string{
		"guardrails.pii: settings must be a mapping":             "guardrails:\n  pii:\n",
		"guardrails.models.nope: no model alias of that name":    "guardrails:\n  models:\n    nope: {pii: {}}\n",
		"guardrails.keys.ci.secrets: settings must be a mapping": "guardrails:\n  keys:\n    ci:\n      secrets:\n",
		"guardrails.models.fast.pii: settings must be a mapping": "models:\n  fast: {provider: groq, model: x}\nguardrails:\n  models:\n    fast:\n      pii:\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}

func TestMerge(t *testing.T) {
	global := GuardRules{"pii": {"action": "mask", "types": []any{"email", "iban"}}, "secrets": {}}
	key := GuardRules{"pii": {"types": []any{"email"}}, "keywords": {"words": []any{"x"}}}
	got := Merge(global, nil, key)
	want := GuardRules{
		"pii":      {"action": "mask", "types": []any{"email"}}, // field by field; lists replaced
		"secrets":  {},
		"keywords": {"words": []any{"x"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Merge = %#v", got)
	}
	if !reflect.DeepEqual(global["pii"]["types"], []any{"email", "iban"}) || len(global) != 2 {
		t.Error("Merge mutated its input")
	}
	got["secrets"]["action"] = "log"
	if len(global["secrets"]) != 0 {
		t.Error("merged rules share maps with the input")
	}
	if m := Merge(); len(m) != 0 {
		t.Error("Merge of nothing is empty")
	}
}
