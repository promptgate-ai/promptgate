// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package catalog

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestBuiltinPresets(t *testing.T) {
	c := Builtin()
	for _, name := range []string{"openai", "anthropic", "gemini", "groq", "mistral", "together", "deepseek", "openrouter", "xai", "kimi", "ollama"} {
		p, ok := c.Get(name)
		if !ok {
			t.Fatalf("preset %q missing", name)
		}
		if !strings.HasPrefix(p.BaseURL, "http") || p.Label == "" {
			t.Errorf("%s: incomplete preset %+v", name, p)
		}
	}
	if a, _ := c.Get("anthropic"); a.Auth != AuthXAPIKey || a.Headers["anthropic-version"] == "" {
		t.Errorf("anthropic auth/headers wrong: %+v", a)
	}
	if names := c.Names(); names[0] != "anthropic" || len(names) != 13 {
		t.Errorf("names = %v", names)
	}
	if g, _ := c.Get("gemini-native"); g.Type != "gemini" || g.Auth != AuthGoogKey || g.Prices != "gemini" {
		t.Errorf("gemini-native = %+v", g)
	}
}

func TestNewAndRegisterRejectBadPresets(t *testing.T) {
	bad := []string{
		"x: {type: soap, base_url: http://x, auth: bearer}",
		"x: {type: openai, base_url: http://x, auth: magic}",
		"x: {type: openai, auth: bearer}",
		"x: {type: openai, base_url: http://x, auth: bearer, unknown: 1}",
		"[not a map",
	}
	for _, raw := range bad {
		if _, err := New([]byte(raw)); err == nil {
			t.Errorf("New(%q) should fail", raw)
		}
	}
	if err := Builtin().Register(Preset{}); err == nil {
		t.Error("nameless preset must fail")
	}
}

func TestRegisterExtendsCatalog(t *testing.T) {
	c := Builtin()
	err := c.Register(Preset{Name: "acme", Label: "Acme", Type: "openai-compatible", BaseURL: "https://acme.test/v1", Auth: AuthBearer})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DefaultProvider = "acme"
	set, err := Resolve(cfg, c, env(nil))
	if err != nil || set.Default.BaseURL != "https://acme.test/v1" {
		t.Fatalf("plugin preset not resolvable: %v", err)
	}
}

func TestResolveDefaultsAndEnvKeys(t *testing.T) {
	set, err := Resolve(config.Default(), Builtin(), env(map[string]string{"OPENAI_API_KEY": "sk-proj-x"}))
	if err != nil {
		t.Fatal(err)
	}
	if set.Default.Name != "openai" || set.Default.APIKey != "sk-proj-x" || !set.Default.HasServerKey() {
		t.Fatalf("default = %+v", set.Default)
	}
	if a, _ := set.Get("anthropic"); a.HasServerKey() {
		t.Error("anthropic must have no server key without env")
	}
	if o, _ := set.Get("ollama"); !o.HasServerKey() {
		t.Error("auth:none providers need no key")
	}
	if g, _ := set.Get("gemini-native"); g.Preset != "gemini" {
		t.Errorf("gemini-native must price as gemini: %q", g.Preset)
	}
	if len(set.All()) != 13 || set.All()[0].Name != "anthropic" {
		t.Errorf("All() = %d entries", len(set.All()))
	}
	if set.Default.Timeout != 10*time.Minute {
		t.Errorf("timeout = %v", set.Default.Timeout)
	}
}

func TestResolveMergesConfigOverPreset(t *testing.T) {
	cfg := config.Default()
	cfg.DefaultProvider = "work"
	cfg.Providers = map[string]config.Provider{
		"openai": {APIKey: "sk-from-config", BaseURL: "https://proxy.corp/v1/", Headers: map[string]string{"OpenAI-Organization": "org-1"}},
		"work":   {Preset: "anthropic", APIKey: "sk-ant-work", Timeout: config.Duration(time.Minute)},
		"vllm":   {Type: "openai-compatible", BaseURL: "http://gpu:8000/v1"},
		"claude": {Type: "anthropic", BaseURL: "https://claude.corp/v1"},
		"vertex": {Type: "gemini", BaseURL: "https://gemini.corp/v1beta"},
	}
	set, err := Resolve(cfg, Builtin(), env(map[string]string{"OPENAI_API_KEY": "sk-env"}))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := set.Get("openai")
	if o.APIKey != "sk-from-config" || o.BaseURL != "https://proxy.corp/v1" || o.Headers["OpenAI-Organization"] != "org-1" {
		t.Errorf("openai override = %+v", o)
	}
	w := set.Default
	if v, _ := set.Get("vllm"); v.Preset != "" {
		t.Errorf("custom upstream has no preset: %q", v.Preset)
	}
	if w.Preset != "anthropic" {
		t.Errorf("work preset = %q", w.Preset)
	}
	if w.Name != "work" || w.Type != "anthropic" || w.APIKey != "sk-ant-work" || w.Timeout != time.Minute || w.Headers["anthropic-version"] == "" {
		t.Errorf("work = %+v", w)
	}
	if v, _ := set.Get("vllm"); v.Auth != AuthBearer || v.Label != "vllm" {
		t.Errorf("vllm = %+v", v)
	}
	if c, _ := set.Get("claude"); c.Auth != AuthXAPIKey {
		t.Errorf("custom anthropic must use x-api-key: %+v", c)
	}
	if g, _ := set.Get("vertex"); g.Auth != AuthGoogKey {
		t.Errorf("custom gemini must use x-goog-api-key: %+v", g)
	}
	// Preset itself stays untouched by the override.
	if p, _ := Builtin().Get("openai"); p.BaseURL != "https://api.openai.com/v1" {
		t.Error("preset mutated")
	}
}

func TestResolveErrors(t *testing.T) {
	cases := map[string]func(*config.Config){
		"unknown default": func(c *config.Config) { c.DefaultProvider = "nope" },
		"unknown preset":  func(c *config.Config) { c.Providers = map[string]config.Provider{"x": {Preset: "nope"}} },
		"incomplete":      func(c *config.Config) { c.Providers = map[string]config.Provider{"x": {Type: "openai"}} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := config.Default()
			mutate(cfg)
			if _, err := Resolve(cfg, Builtin(), env(nil)); err == nil {
				t.Error("expected error")
			}
		})
	}
}

func TestMatchKey(t *testing.T) {
	set, err := Resolve(config.Default(), Builtin(), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"sk-ant-api03-x": "anthropic", "gsk_abc": "groq", "sk-or-v1-x": "openrouter",
		"xai-1": "xai", "AIzaSy": "gemini", "sk-proj-1": "openai",
	}
	for key, want := range cases {
		if p, ok := set.MatchKey(key); !ok || p.Name != want {
			t.Errorf("MatchKey(%q) = %v, want %s", key, p, want)
		}
	}
	if _, ok := set.MatchKey("sk-legacy-without-distinct-prefix"); ok {
		t.Error("ambiguous keys must not match")
	}
}
