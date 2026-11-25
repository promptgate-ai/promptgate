// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package snapshot bundles everything a request needs from the config
// into one immutable value. The server swaps whole snapshots atomically on
// reload, so a request always sees one consistent configuration.
package snapshot

import (
	"fmt"
	"net/netip"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/identity"
	"github.com/promptgate-ai/promptgate/internal/lists"
	"github.com/promptgate-ai/promptgate/internal/pricing"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// Snapshot is the read-only runtime state of one config generation.
type Snapshot struct {
	Config    *config.Config
	Providers *catalog.Set
	Keys      *auth.KeyStore
	Pricing   *pricing.Table
	Aliases   map[string]*Alias
	Limits    Limits
	Budgets   Budgets
	Guards    *Guards
	// TrustedProxies may name the client in X-Forwarded-For.
	TrustedProxies []netip.Prefix
	// Users reads the end user a request is for.
	Users *identity.Resolver
	// Endpoints are the AI Gateway's compiled endpoints.
	Endpoints *endpoint.Set
}

// Option adjusts Build.
type Option func(*options)

type options struct {
	lists lists.Resolver
}

// WithLists reads guardrail lists through r; without it, files are read
// and URLs have no entries.
func WithLists(r lists.Resolver) Option { return func(o *options) { o.lists = r } }

// Build resolves providers and indexes keys for cfg.
func Build(cfg *config.Config, cat *catalog.Catalog, getenv func(string) string, opts ...Option) (*Snapshot, error) {
	o := options{lists: lists.Local{}}
	for _, opt := range opts {
		opt(&o)
	}
	providers, err := catalog.Resolve(cfg, cat, getenv)
	if err != nil {
		return nil, err
	}
	keys, err := auth.NewKeyStore(cfg.Keys)
	if err != nil {
		return nil, err
	}
	prices, err := pricing.New(cfg.Pricing)
	if err != nil {
		return nil, err
	}
	aliases, err := buildAliases(cfg, providers)
	if err != nil {
		return nil, err
	}
	limits, err := buildLimits(cfg, providers)
	if err != nil {
		return nil, err
	}
	budgets, err := buildBudgets(cfg, providers)
	if err != nil {
		return nil, err
	}
	guards, err := buildGuards(cfg.Guardrails, providers, o.lists)
	if err != nil {
		return nil, err
	}
	endpoints, err := buildEndpoints(cfg, aliases)
	if err != nil {
		return nil, err
	}
	trusted, err := clientip.ParsePrefixes(cfg.Server.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("server.trusted_proxies: %w", err)
	}
	return &Snapshot{Config: cfg, Providers: providers, Keys: keys, Pricing: prices, Aliases: aliases,
		Limits: limits, Budgets: budgets, Guards: guards, TrustedProxies: trusted, Users: identity.New(cfg.Users),
		Endpoints: endpoints}, nil
}
