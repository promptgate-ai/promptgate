// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"fmt"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/lists"
	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"

	_ "github.com/promptgate-ai/promptgate/internal/guard/builtin" // built-in guards
	// Formats guards may call providers in.
	_ "github.com/promptgate-ai/promptgate/internal/llm/anthropic"
	_ "github.com/promptgate-ai/promptgate/internal/llm/cohere"
	_ "github.com/promptgate-ai/promptgate/internal/llm/gemini"
	_ "github.com/promptgate-ai/promptgate/internal/llm/openai"
)

// Guards resolves the guardrails of a request's scope: the global rules,
// overridden by the model alias's, the endpoint's, then the pg_ key's.
type Guards struct {
	cfg    config.Guardrails
	global *guard.Set
	sets   sync.Map // alias + "\x00" + endpoint + "\x00" + key → *guard.Set
	mcp    sync.Map // server + "\x00" + key → *guard.Set
	apis   sync.Map // API + "\x00" + key → *guard.Set
}

// Empty reports whether no guardrail is configured: the stage is skipped.
func (g *Guards) Empty() bool { return g == nil || g.cfg.IsZero() }

func buildGuards(cfg config.Guardrails, providers *catalog.Set, r lists.Resolver) (*Guards, error) {
	cfg, err := expandLists(cfg, r)
	if err != nil {
		return nil, err
	}
	g := &Guards{cfg: cfg}
	build := func(rules config.GuardRules) (*guard.Set, error) {
		s, err := guard.Build(rules)
		if err != nil {
			return nil, err
		}
		for _, name := range s.Providers() {
			if err := callable(providers, name); err != nil {
				return nil, err
			}
		}
		return s, nil
	}
	if g.global, err = build(cfg.Rules); err != nil {
		return nil, fmt.Errorf("guardrails.%w", err)
	}
	// Validate every override once, so a broken one fails the reload
	// instead of the first request that hits it.
	for name, rules := range cfg.Models {
		if _, err := build(config.Merge(cfg.Rules, rules)); err != nil {
			return nil, fmt.Errorf("guardrails.models.%s.%w", name, err)
		}
	}
	for name, rules := range cfg.Endpoints {
		if _, err := build(config.Merge(cfg.Rules, rules)); err != nil {
			return nil, fmt.Errorf("guardrails.endpoints.%s.%w", name, err)
		}
	}
	for name, rules := range cfg.Keys {
		if _, err := build(config.Merge(cfg.Rules, rules)); err != nil {
			return nil, fmt.Errorf("guardrails.keys.%s.%w", name, err)
		}
	}
	for name, rules := range cfg.MCP {
		if _, err := build(config.Merge(cfg.Rules, rules)); err != nil {
			return nil, fmt.Errorf("guardrails.mcp.%s.%w", name, err)
		}
	}
	for name, rules := range cfg.APIs {
		if _, err := build(config.Merge(cfg.Rules, rules)); err != nil {
			return nil, fmt.Errorf("guardrails.apis.%s.%w", name, err)
		}
	}
	return g, nil
}

// expandLists reads the lists of every scope's rules once per load, so
// the sets built later per request find the entries in place.
func expandLists(cfg config.Guardrails, r lists.Resolver) (config.Guardrails, error) {
	var err error
	if cfg.Rules, err = guard.ExpandLists(cfg.Rules, r); err != nil {
		return cfg, fmt.Errorf("guardrails.%w", err)
	}
	for _, scope := range []struct {
		name  string
		rules *map[string]config.GuardRules
	}{{"models", &cfg.Models}, {"endpoints", &cfg.Endpoints}, {"keys", &cfg.Keys}, {"mcp", &cfg.MCP}, {"apis", &cfg.APIs}} {
		if *scope.rules == nil {
			continue
		}
		expanded := make(map[string]config.GuardRules, len(*scope.rules))
		for name, rules := range *scope.rules {
			if expanded[name], err = guard.ExpandLists(rules, r); err != nil {
				return cfg, fmt.Errorf("guardrails.%s.%s.%w", scope.name, name, err)
			}
		}
		*scope.rules = expanded
	}
	return cfg, nil
}

// callable checks a provider a guard calls: it exists, has a
// server-side key and speaks a format PromptGate can write.
func callable(providers *catalog.Set, name string) error {
	p, ok := providers.Get(name)
	switch {
	case !ok:
		return fmt.Errorf("guard calls provider %q, which isn't configured", name)
	case !p.HasServerKey():
		return fmt.Errorf("guard calls provider %q, which has no server-side api_key", name)
	}
	if _, ok := llm.UpstreamFormat(p.Type); !ok {
		return fmt.Errorf("guard calls provider %q, whose type %s PromptGate can't call", name, p.Type)
	}
	return nil
}

// For returns the guards for a model alias, an endpoint and a pg_ key
// (any may be empty). Sets are built once per combination and cached.
func (g *Guards) For(alias, endpoint, key string) (*guard.Set, error) {
	m, e, k := g.cfg.Models[alias], g.cfg.Endpoints[endpoint], g.cfg.Keys[key]
	if m == nil && e == nil && k == nil {
		return g.global, nil
	}
	id := alias + "\x00" + endpoint + "\x00" + key
	if s, ok := g.sets.Load(id); ok {
		return s.(*guard.Set), nil
	}
	s, err := guard.Build(config.Merge(g.cfg.Rules, m, e, k))
	if err != nil {
		return nil, err
	}
	g.sets.Store(id, s)
	return s, nil
}

// ForMCP returns the guards for a call through the MCP gateway: the
// global rules, overridden by the server's (guardrails.mcp), then the
// pg_ key's. Cached per combination like For.
func (g *Guards) ForMCP(server, key string) (*guard.Set, error) {
	if g == nil {
		return nil, nil
	}
	sv, k := g.cfg.MCP[server], g.cfg.Keys[key]
	if sv == nil && k == nil {
		return g.global, nil
	}
	id := server + "\x00" + key
	if s, ok := g.mcp.Load(id); ok {
		return s.(*guard.Set), nil
	}
	s, err := guard.Build(config.Merge(g.cfg.Rules, sv, k))
	if err != nil {
		return nil, err
	}
	g.mcp.Store(id, s)
	return s, nil
}

// ForAPI returns the guards for a call through the API Gateway: the
// global rules, overridden by the API's (guardrails.apis), then the
// pg_ key's. Cached per combination like For.
func (g *Guards) ForAPI(api, key string) (*guard.Set, error) {
	if g == nil {
		return nil, nil
	}
	a, k := g.cfg.APIs[api], g.cfg.Keys[key]
	if a == nil && k == nil {
		return g.global, nil
	}
	id := api + "\x00" + key
	if s, ok := g.apis.Load(id); ok {
		return s.(*guard.Set), nil
	}
	s, err := guard.Build(config.Merge(g.cfg.Rules, a, k))
	if err != nil {
		return nil, err
	}
	g.apis.Store(id, s)
	return s, nil
}
