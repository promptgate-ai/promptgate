// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"fmt"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
)

// Rule is a limit ready for the limiter, with its config text for errors.
type Rule struct {
	ratelimit.Rule
	Text string // "60/m"
}

// RuleSet is one scope's limits: per name, plus "*" for all others.
type RuleSet struct {
	named map[string]Rule
	any   *Rule
}

// For returns the rule that applies to name.
func (rs RuleSet) For(name string) (Rule, bool) {
	if r, ok := rs.named[name]; ok {
		return r, true
	}
	if rs.any != nil {
		return *rs.any, true
	}
	return Rule{}, false
}

// Limits are the resolved rate limits of a snapshot.
type Limits struct {
	Keys, Models, Providers RuleSet
	Empty                   bool // nothing configured: skip the stage
}

func buildLimits(cfg *config.Config, providers *catalog.Set) (Limits, error) {
	ls := cfg.Limits
	out := Limits{Empty: len(ls.Keys)+len(ls.Models)+len(ls.Providers) == 0}
	var err error
	// Keys may be named before `promptgate keys create` adds them, and a
	// deleted key must not break the next reload.
	if out.Keys, err = ruleSet("keys", ls.Keys, func(string) bool { return true }); err != nil {
		return out, err
	}
	if out.Models, err = ruleSet("models", ls.Models, func(n string) bool { _, ok := cfg.Models[n]; return ok }); err != nil {
		return out, err
	}
	out.Providers, err = ruleSet("providers", ls.Providers, func(n string) bool { _, ok := providers.Get(n); return ok })
	return out, err
}

func ruleSet(scope string, m map[string]config.Limit, exists func(string) bool) (RuleSet, error) {
	rs := RuleSet{named: make(map[string]Rule, len(m))}
	for name, l := range m {
		r := Rule{Rule: ratelimit.Rule{Rate: l.Requests.PerSecond(), Burst: float64(l.Capacity())}, Text: l.Requests.String()}
		if name == config.AnyLimit {
			rs.any = &r
			continue
		}
		if !exists(name) {
			return rs, fmt.Errorf("limits.%s.%s: no such %s", scope, name, scope[:len(scope)-1])
		}
		rs.named[name] = r
	}
	return rs, nil
}
