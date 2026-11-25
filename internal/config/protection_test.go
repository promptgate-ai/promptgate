// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseProtection(t *testing.T) {
	for in, want := range map[string]Protection{"recommended": ProtectRecommended, " Strict ": ProtectStrict, "LOG": ProtectLog, "off": ProtectOff} {
		if got, err := ParseProtection(in); err != nil || got != want {
			t.Errorf("%q = %q, %v", in, got, err)
		}
	}
	if _, err := ParseProtection("max"); err == nil {
		t.Error("unknown level accepted")
	}
}

// TestNoConfigProtects: without a config file, the recommended
// guardrails apply; a config file without guardrails keeps none.
func TestNoConfigProtects(t *testing.T) {
	dir := t.TempDir()
	cfg, src, err := Load(Options{Path: filepath.Join(dir, "missing.yaml"), Getenv: func(string) string { return "" }})
	if err != nil || src.Loaded {
		t.Fatal(err)
	}
	r := cfg.Guardrails.Rules
	if r["secrets"]["action"] != "mask" || r["pii"]["action"] != "redact" || r["prompt_injection"] == nil || r["token_saver"] == nil {
		t.Errorf("defaults without a file = %v", r)
	}
	cfg, _, err = Load(Options{Path: write(t, "version: 1\n"), Getenv: func(string) string { return "" }})
	if err != nil || len(cfg.Guardrails.Rules) != 0 {
		t.Errorf("a file without guardrails = %v, %v", cfg.Guardrails.Rules, err)
	}
}

// TestGuardrailsPickedOneByOne: the guards picked are the ones that load,
// with the recommended settings; none picked leaves only comments.
func TestGuardrailsPickedOneByOne(t *testing.T) {
	cfg, _, err := Load(Options{Path: write(t, GuardrailsYAMLFor([]string{"pii", "attachments"})), Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	r := cfg.Guardrails.Rules
	if len(r) != 2 || r["pii"]["action"] != "redact" || r["attachments"]["unreadable"] != "block" {
		t.Errorf("picked = %v", r)
	}
	cfg, _, err = Load(Options{Path: write(t, GuardrailsYAMLFor(nil)), Getenv: func(string) string { return "" }})
	if err != nil || len(cfg.Guardrails.Rules) != 0 {
		t.Errorf("none picked = %v, %v", cfg.Guardrails.Rules, err)
	}
	if got := GuardrailsYAMLFor([]string{"secrets"}); !strings.HasPrefix(got, "# Guardrails inspect") || !strings.Contains(got, "\nguardrails:\n  secrets:") {
		t.Errorf("rendering:\n%s", got)
	}
}
