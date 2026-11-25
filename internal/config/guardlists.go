// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"path/filepath"
)

// resolveListFiles makes the file of every guardrail lists entry
// absolute: relative to the config file's directory. Everything else
// about an entry is checked when the guards are built.
func (g *Guardrails) resolveListFiles(dir string) {
	g.EachRules(func(_ string, rules GuardRules) {
		for _, rule := range rules {
			items, _ := rule["lists"].([]any)
			for _, item := range items {
				var m map[string]any
				switch v := item.(type) { // nested mappings decode as GuardRule
				case GuardRule:
					m = v
				case map[string]any:
					m = v
				}
				f, _ := m["file"].(string)
				if f == "" {
					continue
				}
				if !filepath.IsAbs(f) {
					m["file"] = filepath.Join(dir, f)
				}
			}
		}
	})
}

// EachRules calls fn with the rules of every scope and its name as the
// config writes it: "guardrails", "guardrails.keys.ci", …
func (g *Guardrails) EachRules(fn func(scope string, rules GuardRules)) {
	fn("guardrails", g.Rules)
	for _, scope := range []struct {
		name  string
		rules map[string]GuardRules
	}{{"models", g.Models}, {"endpoints", g.Endpoints}, {"keys", g.Keys}, {"mcp", g.MCP}, {"apis", g.APIs}} {
		for _, name := range sortedKeys(scope.rules) {
			fn("guardrails."+scope.name+"."+name, scope.rules[name])
		}
	}
}
