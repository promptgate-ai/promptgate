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
// request; Models, Endpoints and Keys override them per model alias, AI
// Gateway endpoint and pg_ key, field by field — the key wins over the
// endpoint, the endpoint over the alias, the alias over the global rule:
//
//	guardrails:
//	  secrets: { action: block }
//	  pii: { action: mask }
//	  keys:
//	    ci: { pii: { action: log } }
type Guardrails struct {
	Rules     GuardRules            `yaml:",inline"`
	Models    map[string]GuardRules `yaml:"models"`
	Endpoints map[string]GuardRules `yaml:"endpoints"`
	Keys      map[string]GuardRules `yaml:"keys"`
	// MCP overrides the rules per MCP server, for tool arguments and
	// results; the key still wins.
	MCP map[string]GuardRules `yaml:"mcp"`
	// APIs overrides the rules per API Gateway API, for request and
	// response bodies; the key still wins.
	APIs map[string]GuardRules `yaml:"apis"`
}

// IsZero reports whether no guardrail is configured anywhere.
func (g Guardrails) IsZero() bool {
	return len(g.Rules) == 0 && len(g.Models) == 0 && len(g.Endpoints) == 0 && len(g.Keys) == 0 && len(g.MCP) == 0 && len(g.APIs) == 0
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

func (g Guardrails) validate(models map[string]Model, endpoints map[string]Endpoint) []error {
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
	for _, e := range sortedKeys(g.Endpoints) {
		if _, ok := endpoints[e]; !ok {
			errs = append(errs, fmt.Errorf("guardrails.endpoints.%s: no endpoint of that name", e))
		}
		check("guardrails.endpoints."+e, g.Endpoints[e])
	}
	for _, k := range sortedKeys(g.Keys) {
		check("guardrails.keys."+k, g.Keys[k])
	}
	for _, s := range sortedKeys(g.MCP) {
		check("guardrails.mcp."+s, g.MCP[s]) // the server is checked with mcp:
	}
	for _, a := range sortedKeys(g.APIs) {
		check("guardrails.apis."+a, g.APIs[a]) // the API is checked with apis:
	}
	return errs
}
