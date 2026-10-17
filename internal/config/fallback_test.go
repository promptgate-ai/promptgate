// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
)

func TestParseTrigger(t *testing.T) {
	def, err := ParseTrigger(nil)
	if err != nil || !def.Unreachable || !def.Status(429) || !def.Status(503) || !def.Status(529) || def.Status(400) || def.Status(200) {
		t.Errorf("default trigger = %+v %v", def, err)
	}
	custom, err := ParseTrigger([]string{"529", " 4XX "})
	if err != nil || custom.Unreachable || !custom.Status(529) || custom.Status(503) || !custom.Status(404) {
		t.Errorf("custom trigger = %+v %v", custom, err)
	}
	for _, bad := range []string{"200", "3xx", "teapot", "600"} {
		if _, err := ParseTrigger([]string{bad}); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestFallbacksYAML(t *testing.T) {
	path := write(t, `models:
  smart:
    provider: anthropic
    model: claude-sonnet-4-5
    fallbacks: [openai:gpt-4o, fast]
    fallback_on: [529, 5xx]
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if m := cfg.Models["smart"]; len(m.Fallbacks) != 2 || m.FallbackOn[0] != "529" {
		t.Errorf("model = %+v", m)
	}
	bad := map[string]string{
		"must name another":  "models:\n  a: {provider: openai, model: x, fallbacks: [a]}\n",
		"is not a 4xx/5xx":   "models:\n  a: {provider: openai, model: x, fallback_on: [302]}\n",
		"must name another ": "models:\n  a: {provider: openai, model: x, fallbacks: ['']}\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)})
		if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(want)) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}
