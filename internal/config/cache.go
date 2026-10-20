// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import "errors"

// DefaultCacheBytes bounds the answer cache shared by all endpoints.
const DefaultCacheBytes = 64 << 20

// Cache configures the answer cache shared by all endpoints.
type Cache struct {
	// MaxBytes is the memory the cache may hold; least recently used
	// answers go first.
	MaxBytes int64 `yaml:"max_bytes"`
}

// EndpointCache turns on the answer cache for one endpoint.
type EndpointCache struct {
	// TTL is how long an answer is reused.
	TTL Duration `yaml:"ttl" json:"ttl"`
	// Scope is who shares answers: key (default) — callers with the same
	// pg_ key; user — the same key and end user; endpoint — everyone.
	Scope string `yaml:"scope,omitempty" json:"scope,omitempty"`
}

// Cache scopes.
const (
	CacheScopeKey      = "key"
	CacheScopeUser     = "user"
	CacheScopeEndpoint = "endpoint"
)

func (c *EndpointCache) validate(sessions bool) error {
	switch {
	case c.TTL <= 0:
		return errors.New("cache.ttl: must be set, e.g. 10m")
	case c.Scope != "" && c.Scope != CacheScopeKey && c.Scope != CacheScopeUser && c.Scope != CacheScopeEndpoint:
		return errors.New("cache.scope: must be key, user or endpoint")
	case sessions:
		return errors.New("cache and sessions don't combine: every turn of a conversation is new")
	}
	return nil
}
