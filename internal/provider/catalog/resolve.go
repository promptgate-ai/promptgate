// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package catalog

import (
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// Provider is a fully resolved upstream, ready for the proxy.
type Provider struct {
	Name string
	// Preset keys the price table: the catalogue entry this provider
	// derives from, or the entry its `prices` names. Empty for fully
	// custom upstreams.
	Preset      string
	Label       string
	Type        string
	BaseURL     string
	Auth        AuthScheme
	APIKey      string // server-side key; empty when none is configured
	APIKeyEnv   string
	KeyPrefixes []string
	Headers     map[string]string
	Timeout     time.Duration
}

// HasServerKey reports whether a server-side key is available.
func (p *Provider) HasServerKey() bool { return p.APIKey != "" || p.Auth == AuthNone }

// Set is the resolved provider table of one config snapshot.
type Set struct {
	byName  map[string]*Provider
	Default *Provider
}

// Get returns the named provider.
func (s *Set) Get(name string) (*Provider, bool) {
	p, ok := s.byName[name]
	return p, ok
}

// All returns every provider sorted by name.
func (s *Set) All() []*Provider {
	out := make([]*Provider, 0, len(s.byName))
	for _, p := range s.byName {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Resolve merges every catalogue preset with the providers section of cfg
// (config wins field by field) and picks the default provider. Presets
// are always available, so `--provider groq` works without any config.
func Resolve(cfg *config.Config, cat *Catalog, getenv func(string) string) (*Set, error) {
	set := &Set{byName: map[string]*Provider{}}
	for _, name := range cat.Names() {
		p, _ := cat.Get(name)
		set.byName[name] = fromPreset(p, getenv)
	}
	var errs []error
	for name, entry := range cfg.Providers {
		p, err := merge(name, entry, cat, set.byName[name], getenv)
		if err != nil {
			errs = append(errs, fmt.Errorf("providers.%s: %w", name, err))
			continue
		}
		set.byName[name] = p
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	def, ok := set.byName[cfg.DefaultProvider]
	if !ok {
		return nil, fmt.Errorf("default_provider: unknown provider %q (available: %s)",
			cfg.DefaultProvider, strings.Join(names(set), ", "))
	}
	set.Default = def
	return set, nil
}

func fromPreset(p Preset, getenv func(string) string) *Provider {
	prices := p.Prices
	if prices == "" {
		prices = p.Name
	}
	out := &Provider{
		Name: p.Name, Preset: prices, Label: p.Label, Type: p.Type, BaseURL: p.BaseURL, Auth: p.Auth,
		APIKeyEnv: p.APIKeyEnv, KeyPrefixes: p.KeyPrefixes, Headers: maps.Clone(p.Headers),
		Timeout: config.DefaultProviderTimeout.Std(),
	}
	if p.APIKeyEnv != "" {
		out.APIKey = getenv(p.APIKeyEnv)
	}
	return out
}

// merge applies a config entry on top of its preset. An entry whose name
// is not a preset must name one via `preset`, or define type + base_url.
func merge(name string, e config.Provider, cat *Catalog, base *Provider, getenv func(string) string) (*Provider, error) {
	if e.Preset != "" {
		pre, ok := cat.Get(e.Preset)
		if !ok {
			return nil, fmt.Errorf("unknown preset %q", e.Preset)
		}
		base = fromPreset(pre, getenv)
	}
	if base == nil {
		if e.Type == "" || e.BaseURL == "" {
			return nil, errors.New("not a built-in provider: set `preset`, or `type` and `base_url`")
		}
		base = &Provider{Auth: AuthBearer}
		switch e.Type {
		case "anthropic":
			base.Auth = AuthXAPIKey
		case "gemini":
			base.Auth = AuthGoogKey
		}
	}
	p := *base
	p.Name = name
	if p.Label == "" {
		p.Label = name
	}
	if e.Type != "" {
		p.Type = e.Type
	}
	if e.BaseURL != "" {
		p.BaseURL = strings.TrimRight(e.BaseURL, "/")
	}
	if e.APIKey != "" {
		p.APIKey = e.APIKey
	}
	if e.Timeout > 0 {
		p.Timeout = e.Timeout.Std()
	}
	p.Headers = maps.Clone(base.Headers)
	if len(e.Headers) > 0 {
		if p.Headers == nil {
			p.Headers = map[string]string{}
		}
		maps.Copy(p.Headers, e.Headers)
	}
	return &p, nil
}

func names(s *Set) []string {
	out := make([]string, 0, len(s.byName))
	for n := range s.byName {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// MatchKey returns the provider whose distinctive key prefix matches key
// (longest prefix wins), so a passthrough key routes itself: a `gsk_…`
// key reaches Groq without any configuration.
func (s *Set) MatchKey(key string) (*Provider, bool) {
	var best *Provider
	bestLen := 0
	for _, p := range s.byName {
		for _, prefix := range p.KeyPrefixes {
			if len(prefix) > bestLen && strings.HasPrefix(key, prefix) {
				best, bestLen = p, len(prefix)
			}
		}
	}
	return best, best != nil
}
