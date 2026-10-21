// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func guardsSnapshot(t *testing.T, g config.Guardrails) (*Snapshot, error) {
	t.Helper()
	cfg := config.Default()
	cfg.Models = map[string]config.Model{"fast": {Provider: "groq", Model: "llama"}}
	cfg.Guardrails = g
	return Build(cfg, catalog.Builtin(), func(string) string { return "" })
}

func actions(s *guard.Set) string {
	var out []string
	for _, g := range s.Guards() {
		out = append(out, g.Name+"/"+string(g.Action))
	}
	return strings.Join(out, " ")
}

func TestGuardsCascade(t *testing.T) {
	snap, err := guardsSnapshot(t, config.Guardrails{
		Rules:  config.GuardRules{"keywords": {"words": []any{"x"}}, "length": {"max_chars": 100}},
		Models: map[string]config.GuardRules{"fast": {"keywords": {"action": "mask"}}},
		Keys: map[string]config.GuardRules{
			"ci":  {"keywords": {"action": "log"}},
			"off": {"length": {"enabled": false}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := snap.Guards
	if g.Empty() {
		t.Fatal("configured guardrails are not empty")
	}
	for _, c := range []struct{ alias, key, want string }{
		{"", "", "length/block keywords/block"},
		{"fast", "", "length/block keywords/mask"},
		{"", "ci", "length/block keywords/log"},
		{"fast", "ci", "length/block keywords/log"}, // the key wins over the alias
		{"fast", "off", "keywords/mask"},
		{"other", "nobody", "length/block keywords/block"},
	} {
		s, err := g.For(c.alias, "", c.key)
		if err != nil || actions(s) != c.want {
			t.Errorf("For(%q,%q) = %q %v, want %q", c.alias, c.key, actions(s), err, c.want)
		}
	}
	a, _ := g.For("fast", "", "ci")
	b, _ := g.For("fast", "", "ci")
	if a != b {
		t.Error("sets must be cached")
	}
	global, _ := g.For("", "", "")
	if other, _ := g.For("nope", "", "none"); other != global {
		t.Error("scopes without overrides share the global set")
	}
}

func TestGuardsForMCP(t *testing.T) {
	snap, err := guardsSnapshot(t, config.Guardrails{
		Rules:  config.GuardRules{"keywords": {"words": []any{"x"}}},
		Models: map[string]config.GuardRules{"fast": {"keywords": {"action": "mask"}}},
		MCP:    map[string]config.GuardRules{"files": {"keywords": {"action": "log"}}, "docs": {"secrets": {}}},
		Keys:   map[string]config.GuardRules{"ci": {"keywords": {"action": "mask"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := snap.Guards
	for _, c := range []struct{ server, key, want string }{
		{"github", "", "keywords/block"},
		{"files", "", "keywords/log"},
		{"files", "ci", "keywords/mask"}, // the key wins over the server
		{"docs", "", "keywords/block secrets/block"},
	} {
		s, err := g.ForMCP(c.server, c.key)
		if err != nil || actions(s) != c.want {
			t.Errorf("ForMCP(%q,%q) = %q %v, want %q", c.server, c.key, actions(s), err, c.want)
		}
	}
	if _, err := guardsSnapshot(t, config.Guardrails{MCP: map[string]config.GuardRules{"files": {"nope": {}}}}); err == nil ||
		!strings.Contains(err.Error(), "guardrails.mcp.files.nope") {
		t.Errorf("a broken MCP override fails the build: %v", err)
	}
	var none *Guards
	if s, err := none.ForMCP("x", ""); s != nil || err != nil {
		t.Error("no guards, no set")
	}
}

func TestGuardsEmptyAndErrors(t *testing.T) {
	snap, err := guardsSnapshot(t, config.Guardrails{})
	if err != nil || !snap.Guards.Empty() {
		t.Fatalf("no guardrails: %v", err)
	}
	if s, err := snap.Guards.For("", "", ""); s != nil || err != nil {
		t.Errorf("empty For = %v %v", s, err)
	}
	var nilGuards *Guards
	if !nilGuards.Empty() {
		t.Error("nil Guards is empty")
	}
	cases := map[string]config.Guardrails{
		"guardrails.nope: unknown guardrail":           {Rules: config.GuardRules{"nope": {}}},
		"guardrails.models.fast.keywords: action":      {Models: map[string]config.GuardRules{"fast": {"keywords": {"words": []any{"x"}, "action": "drop"}}}},
		"guardrails.keys.ci.keywords: words must list": {Keys: map[string]config.GuardRules{"ci": {"keywords": {}}}},
		"guardrails.keys.ci.length: set max_chars":     {Keys: map[string]config.GuardRules{"ci": {"length": {}}}},
	}
	for want, g := range cases {
		if _, err := guardsSnapshot(t, g); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}

func TestGuardsForLazyError(t *testing.T) {
	// Each override is valid on its own with the global rules; only the
	// combination is not (min above the key's max).
	snap, err := guardsSnapshot(t, config.Guardrails{
		Rules:  config.GuardRules{"length": {"max_chars": 100}},
		Models: map[string]config.GuardRules{"fast": {"length": {"min_chars": 50}}},
		Keys:   map[string]config.GuardRules{"ci": {"length": {"max_chars": 10}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := snap.Guards.For("fast", "", "ci"); err == nil || !strings.Contains(err.Error(), "min_chars must not exceed") {
		t.Errorf("combination error: %v", err)
	}
}

// Guards that call a model need a provider they can use.
func TestGuardsCallableProviders(t *testing.T) {
	build := func(provider string, providers map[string]config.Provider) error {
		cfg := config.Default()
		cfg.Providers = providers
		cfg.Guardrails = config.Guardrails{Keys: map[string]config.GuardRules{
			"ci": {"pii_contextual": {"provider": provider, "model": "m"}}}}
		_, err := Build(cfg, catalog.Builtin(), func(string) string { return "" })
		return err
	}
	for want, c := range map[string]struct {
		provider  string
		providers map[string]config.Provider
	}{
		`guardrails.keys.ci.guard calls provider "nope", which isn't configured`: {"nope", nil},
		`guard calls provider "openai", which has no server-side api_key`:        {"openai", map[string]config.Provider{"openai": {}}},
		`guard calls provider "odd", whose type nonsense PromptGate can't call`:  {"odd", map[string]config.Provider{"odd": {Type: "nonsense", BaseURL: "http://x", APIKey: "k"}}},
	} {
		if err := build(c.provider, c.providers); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	if err := build("openai", map[string]config.Provider{"openai": {APIKey: "sk-x"}}); err != nil {
		t.Errorf("usable provider: %v", err)
	}
}
