// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func TestAliases(t *testing.T) {
	cfg := config.Default()
	cfg.Models = map[string]config.Model{
		"fast": {Provider: "groq", Model: "llama", System: "Be brief.",
			Params: map[string]any{"temperature": 0.2, "max_tokens": 500, "stop": []any{"END"}}},
	}
	s, err := Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"fast", "promptgate:fast"} {
		a, _ := s.Alias(model)
		if a == nil || a.Provider.Name != "groq" || a.Model != "llama" {
			t.Fatalf("Alias(%q) = %+v", model, a)
		}
	}
	a, _ := s.Alias("fast")
	if len(a.Params) != 3 || a.Params[0].Key != "max_tokens" || string(a.Params[1].Raw) != `["END"]` || string(a.Params[2].Raw) != `0.2` {
		t.Errorf("params = %+v", a.Params)
	}
	if a, explicit := s.Alias("promptgate:nope"); a != nil || !explicit {
		t.Error("unknown explicit alias must be reported as explicit miss")
	}
	if a, explicit := s.Alias("gpt-4o"); a != nil || explicit {
		t.Error("plain model names are not aliases")
	}
}

func TestAliasErrors(t *testing.T) {
	cfg := config.Default()
	cfg.Models = map[string]config.Model{"x": {Provider: "nope", Model: "m"}}
	if _, err := Build(cfg, catalog.Builtin(), func(string) string { return "" }); err == nil {
		t.Error("unknown provider must fail")
	}
	cfg.Models = map[string]config.Model{"x": {Provider: "openai", Model: "m", Params: map[string]any{"bad": make(chan int)}}}
	if _, err := Build(cfg, catalog.Builtin(), func(string) string { return "" }); err == nil {
		t.Error("unencodable param must fail")
	}
}

func TestAliasFallbacks(t *testing.T) {
	cfg := config.Default()
	cfg.Models = map[string]config.Model{
		"smart": {Provider: "anthropic", Model: "claude", System: "S",
			Fallbacks: []string{"openai:gpt-4o", "fast", "promptgate:fast"}, FallbackOn: []string{"529"}},
		"fast": {Provider: "groq", Model: "llama", Fallbacks: []string{"smart"}},
	}
	s, err := Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	smart := s.Aliases["smart"]
	if len(smart.Fallbacks) != 3 || !smart.Trigger.Status(529) || smart.Trigger.Status(503) || smart.Trigger.Unreachable {
		t.Fatalf("smart = %+v", smart)
	}
	if fb := smart.Fallbacks[0]; fb.Provider.Name != "openai" || fb.Model != "gpt-4o" || fb.Alias != smart {
		t.Errorf("provider:model fallback = %+v", fb)
	}
	if fb := smart.Fallbacks[1]; fb.Provider.Name != "groq" || fb.Model != "llama" || fb.Alias.Name != "fast" {
		t.Errorf("alias fallback = %+v", fb)
	}
	if fast := s.Aliases["fast"]; !fast.Trigger.Status(503) || fast.Fallbacks[0].Alias != smart {
		t.Errorf("fast = %+v", fast)
	}
	for _, ref := range []string{"nope", "nope:model", "openai:"} {
		cfg.Models = map[string]config.Model{"a": {Provider: "openai", Model: "m", Fallbacks: []string{ref}}}
		if _, err := Build(cfg, catalog.Builtin(), func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), "neither an alias") {
			t.Errorf("%q: %v", ref, err)
		}
	}
}
