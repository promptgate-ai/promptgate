// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"maps"
)

// GuardRule is the settings of one guardrail, e.g. {action: block,
// patterns: [...]}. Its fields belong to the guard; `enabled` and
// `action` are common to all.
type GuardRule map[string]any

// GuardRules maps guard names (secrets, pii, keywords, …) to settings.
type GuardRules map[string]GuardRule

// Guardrails configures request inspection. Rules apply to every
// request; Models and Keys override them per model alias and per pg_
// key, field by field — the key wins over the alias, the alias over the
// global rule:
//
//	guardrails:
//	  secrets: { action: block }
//	  pii: { action: mask }
//	  keys:
//	    ci: { pii: { action: log } }
type Guardrails struct {
	Rules  GuardRules            `yaml:",inline"`
	Models map[string]GuardRules `yaml:"models"`
	Keys   map[string]GuardRules `yaml:"keys"`
}

// IsZero reports whether no guardrail is configured anywhere.
func (g Guardrails) IsZero() bool {
	return len(g.Rules) == 0 && len(g.Models) == 0 && len(g.Keys) == 0
}

// Merge layers rule sets, later ones winning field by field.
func Merge(layers ...GuardRules) GuardRules {
	out := GuardRules{}
	for _, l := range layers {
		for name, r := range l {
			merged := maps.Clone(out[name])
			if merged == nil {
				merged = GuardRule{}
			}
			maps.Copy(merged, r)
			out[name] = merged
		}
	}
	return out
}

func (g Guardrails) validate(models map[string]Model) []error {
	var errs []error
	check := func(where string, rules GuardRules) {
		for _, name := range sortedKeys(rules) {
			if rules[name] == nil {
				errs = append(errs, fmt.Errorf("%s.%s: settings must be a mapping (use {} for defaults)", where, name))
			}
		}
	}
	check("guardrails", g.Rules)
	for _, m := range sortedKeys(g.Models) {
		if _, ok := models[m]; !ok {
			errs = append(errs, fmt.Errorf("guardrails.models.%s: no model alias of that name", m))
		}
		check("guardrails.models."+m, g.Models[m])
	}
	for _, k := range sortedKeys(g.Keys) {
		check("guardrails.keys."+k, g.Keys[k])
	}
	return errs
}
