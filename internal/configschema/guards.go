// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configschema

import (
	"reflect"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/lists"
)

// guardrails is the guardrails section: the rules for every request,
// and the same rules again per model alias, endpoint, key, MCP server
// and API.
func (g *gen) guardrails() map[string]any {
	props := map[string]any{}
	for name, s := range g.guardProps() {
		props[name] = s
	}
	for _, scope := range []string{"models", "endpoints", "keys", "mcp", "apis"} {
		props[scope] = map[string]any{"type": "object", "additionalProperties": g.schema(guardRulesType)}
		if d := g.docs["config.Guardrails."+field(scope)]; d != "" {
			props[scope] = withDescription(props[scope].(map[string]any), d)
		}
	}
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false,
		"description": g.docs["config.Guardrails"]}
}

// guardRules is one scope's rules: guard name to its settings.
func (g *gen) guardRules() map[string]any {
	return map[string]any{"type": "object", "properties": g.guardProps(), "additionalProperties": false,
		"description": "Guardrails by name, each with its settings."}
}

func (g *gen) guardProps() map[string]any {
	props := map[string]any{}
	for _, spec := range guard.Specs() {
		props[spec.Name] = g.ref("guard."+spec.Name, func() map[string]any { return g.guard(spec) })
	}
	return props
}

// guard describes one guardrail's settings: the common ones every
// guard takes, and the guard's own.
func (g *gen) guard(spec guard.Spec) map[string]any {
	actions := []any{}
	for _, a := range spec.ValidActions() {
		actions = append(actions, string(a))
	}
	roles, byRole := []any{}, map[string]any{}
	for _, r := range guard.Roles {
		roles = append(roles, r)
		byRole[r] = map[string]any{"enum": actions}
	}
	props := map[string]any{
		"enabled": withDescription(scalar("boolean"), "false turns the guard off here, e.g. in a key's override."),
		"action": map[string]any{"enum": actions,
			"description": "What happens on a finding; the default is " + string(spec.Actions[0]) + "."},
		"roles": map[string]any{"description": "Whose messages it reads: a list of roles, or roles mapped to their own action.",
			"anyOf": []any{
				map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"enum": roles}},
				map[string]any{"type": "object", "minProperties": 1, "properties": byRole, "additionalProperties": false},
			}},
	}
	if spec.Lists != nil {
		props["lists"] = map[string]any{"type": "array", "items": g.schema(reflect.TypeFor[lists.Source]()),
			"description": "Files and URLs whose entries extend " + quoteList(spec.Lists.Into) + "."}
	}
	if spec.Settings != nil {
		g.fields(reflect.TypeOf(spec.Settings), props)
	}
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if spec.Settings != nil {
		t := reflect.TypeOf(spec.Settings)
		// "tokenSaver trims …" reads "token_saver trims …"
		if d := g.docs[key(t)]; d != "" {
			s["description"] = spec.Name + strings.TrimPrefix(d, t.Name())
		}
	}
	return s
}

// field is the Go field name of a guardrails scope.
func field(scope string) string {
	switch scope {
	case "mcp":
		return "MCP"
	case "apis":
		return "APIs"
	}
	return string(scope[0]-'a'+'A') + scope[1:]
}

func quoteList(s []string) string {
	s = slices.Clone(s)
	for i := range s {
		s[i] = "`" + s[i] + "`"
	}
	out := s[0]
	for _, x := range s[1:] {
		out += " or " + x
	}
	return out
}
