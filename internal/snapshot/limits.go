// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
)

// Rule is a limit ready for the limiter, with its config text for errors.
type Rule struct {
	ratelimit.Rule
	Text string // "60/m"
}

// Scoped holds one scope's settings: per name, plus "*" for all others.
type Scoped[T any] struct {
	named map[string]T
	any   *T
}

// For returns the setting that applies to name.
func (s Scoped[T]) For(name string) (T, bool) {
	if v, ok := s.named[name]; ok {
		return v, true
	}
	if s.any != nil {
		return *s.any, true
	}
	var zero T
	return zero, false
}

// Named returns the setting of exactly name, without the "*" fallback.
func (s Scoped[T]) Named(name string) (T, bool) {
	v, ok := s.named[name]
	return v, ok
}

// scoped builds a Scoped from a config map, checking names with exists
// and converting each entry with conv.
func scoped[C, T any](scope string, m map[string]C, exists func(string) bool, conv func(C) T) (Scoped[T], error) {
	s := Scoped[T]{named: make(map[string]T, len(m))}
	for name, c := range m {
		v := conv(c)
		if name == config.AnyLimit {
			s.any = &v
			continue
		}
		if !exists(name) {
			return s, fmt.Errorf("%s.%s: no such %s", scope, name, noun(scope))
		}
		s.named[name] = v
	}
	return s, nil
}

// noun names what a scope's entries refer to: "limits.models" → "model".
func noun(scope string) string {
	_, last, _ := strings.Cut(scope, ".")
	return strings.TrimSuffix(last, "s")
}

// RuleSet is one scope's rate limits.
type RuleSet = Scoped[Rule]

func toRule(l config.Limit) Rule {
	return Rule{Rule: ratelimit.Rule{Rate: l.Requests.PerSecond(), Burst: float64(l.Capacity())}, Text: l.Requests.String()}
}

// anyName accepts every name: keys may be named before `promptgate keys
// create` adds them, and deleting a key must not break the next reload.
func anyName(string) bool { return true }

func hasEndpoint(cfg *config.Config) func(string) bool {
	return func(n string) bool { _, ok := cfg.Endpoints[n]; return ok }
}

func hasProvider(set *catalog.Set) func(string) bool {
	return func(n string) bool { _, ok := set.Get(n); return ok }
}

// Limits are the resolved rate limits of a snapshot.
type Limits struct {
	Keys, Models, Providers, Users, Endpoints RuleSet
	Empty                                     bool // no model limits configured: skip the stage
	// MCP holds limits.mcp: servers ("files", "*" for every other
	// server) and single tools ("github/create_issue", looked up with
	// Named). The MCP gateway applies them; config validation checked
	// the names.
	MCP RuleSet
	// APIs holds limits.apis, one shared bucket per API ("*" for every
	// other API); the API Gateway applies them.
	APIs RuleSet
}

func buildLimits(cfg *config.Config, providers *catalog.Set) (Limits, error) {
	ls := cfg.Limits
	out := Limits{Empty: len(ls.Keys)+len(ls.Models)+len(ls.Providers)+len(ls.Users)+len(ls.Endpoints) == 0}
	var err error
	if out.Keys, err = scoped("limits.keys", ls.Keys, anyName, toRule); err != nil {
		return out, err
	}
	// User ids are checked by config validation; any valid one may come.
	if out.Users, err = scoped("limits.users", ls.Users, anyName, toRule); err != nil {
		return out, err
	}
	if out.Endpoints, err = scoped("limits.endpoints", ls.Endpoints, hasEndpoint(cfg), toRule); err != nil {
		return out, err
	}
	hasModel := func(n string) bool { _, ok := cfg.Models[n]; return ok }
	if out.Models, err = scoped("limits.models", ls.Models, hasModel, toRule); err != nil {
		return out, err
	}
	if out.MCP, err = scoped("limits.mcp", ls.MCP, anyName, toRule); err != nil {
		return out, err
	}
	if out.APIs, err = scoped("limits.apis", ls.APIs, anyName, toRule); err != nil {
		return out, err
	}
	out.Providers, err = scoped("limits.providers", ls.Providers, hasProvider(providers), toRule)
	return out, err
}
