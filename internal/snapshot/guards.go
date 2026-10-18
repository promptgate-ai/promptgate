// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"fmt"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"

	_ "github.com/promptgate-ai/promptgate/internal/guard/builtin" // built-in guards
)

// Guards resolves the guardrails of a request's scope: the global rules,
// overridden by the model alias's, overridden by the pg_ key's.
type Guards struct {
	cfg    config.Guardrails
	global *guard.Set
	sets   sync.Map // alias + "\x00" + key → *guard.Set
}

// Empty reports whether no guardrail is configured: the stage is skipped.
func (g *Guards) Empty() bool { return g == nil || g.cfg.IsZero() }

func buildGuards(cfg config.Guardrails) (*Guards, error) {
	g := &Guards{cfg: cfg}
	var err error
	if g.global, err = guard.Build(cfg.Rules); err != nil {
		return nil, fmt.Errorf("guardrails.%w", err)
	}
	// Validate every override once, so a broken one fails the reload
	// instead of the first request that hits it.
	for name, rules := range cfg.Models {
		if _, err := guard.Build(config.Merge(cfg.Rules, rules)); err != nil {
			return nil, fmt.Errorf("guardrails.models.%s.%w", name, err)
		}
	}
	for name, rules := range cfg.Keys {
		if _, err := guard.Build(config.Merge(cfg.Rules, rules)); err != nil {
			return nil, fmt.Errorf("guardrails.keys.%s.%w", name, err)
		}
	}
	return g, nil
}

// For returns the guards for a model alias and a pg_ key (either may be
// empty). Sets are built once per combination and cached.
func (g *Guards) For(alias, key string) (*guard.Set, error) {
	m, k := g.cfg.Models[alias], g.cfg.Keys[key]
	if m == nil && k == nil {
		return g.global, nil
	}
	id := alias + "\x00" + key
	if s, ok := g.sets.Load(id); ok {
		return s.(*guard.Set), nil
	}
	s, err := guard.Build(config.Merge(g.cfg.Rules, m, k))
	if err != nil {
		return nil, err
	}
	g.sets.Store(id, s)
	return s, nil
}
