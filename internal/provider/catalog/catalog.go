// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package catalog holds the provider presets (built in, extendable at
// runtime) and resolves them together with promptgate.yaml into the set
// of providers the proxy can route to.
package catalog

import (
	_ "embed"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// AuthScheme is how a provider expects its API key.
type AuthScheme string

// Supported auth schemes.
const (
	AuthBearer  AuthScheme = "bearer"         // Authorization: Bearer <key>
	AuthXAPIKey AuthScheme = "x-api-key"      // x-api-key: <key>
	AuthGoogKey AuthScheme = "x-goog-api-key" // x-goog-api-key: <key> (Gemini native)
	AuthNone    AuthScheme = "none"
)

// Preset is one catalogue entry.
type Preset struct {
	Name        string            `yaml:"-"`
	Label       string            `yaml:"label"`
	Type        string            `yaml:"type"`
	BaseURL     string            `yaml:"base_url"`
	Auth        AuthScheme        `yaml:"auth"`
	APIKeyEnv   string            `yaml:"api_key_env"`
	KeyPrefixes []string          `yaml:"key_prefixes"`
	Headers     map[string]string `yaml:"headers"`
	// Prices names the price table entry; default is the preset name.
	Prices string `yaml:"prices"`
}

// Types are the wire formats a provider can speak.
var Types = []string{"openai", "anthropic", "openai-compatible", "gemini", "cohere"}

//go:embed presets.yaml
var builtinYAML []byte

// Catalog is a concurrency-safe registry of presets.
type Catalog struct {
	mu      sync.RWMutex
	presets map[string]Preset
}

// New parses presets from YAML.
func New(raw []byte) (*Catalog, error) {
	var m map[string]Preset
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	c := &Catalog{presets: make(map[string]Preset, len(m))}
	for name, p := range m {
		p.Name = name
		if err := c.Register(p); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Builtin returns a fresh catalogue of the embedded presets.
func Builtin() *Catalog {
	c, err := New(builtinYAML)
	if err != nil {
		panic(err) // embedded data is covered by tests
	}
	return c
}

// Register adds or replaces a preset — the seam plugins use to ship
// providers.
func (c *Catalog) Register(p Preset) error {
	if p.Name == "" {
		return fmt.Errorf("catalog: preset without name")
	}
	if err := checkPreset(p); err != nil {
		return fmt.Errorf("catalog: %s: %w", p.Name, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.presets[p.Name] = p
	return nil
}

// Get returns the named preset.
func (c *Catalog) Get(name string) (Preset, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.presets[name]
	return p, ok
}

// Names lists all presets in alphabetical order.
func (c *Catalog) Names() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	names := make([]string, 0, len(c.presets))
	for n := range c.presets {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func checkPreset(p Preset) error {
	if !slices.Contains(Types, p.Type) {
		return fmt.Errorf("unknown type %q", p.Type)
	}
	switch p.Auth {
	case AuthBearer, AuthXAPIKey, AuthGoogKey, AuthNone:
	default:
		return fmt.Errorf("unknown auth %q", p.Auth)
	}
	if p.BaseURL == "" {
		return fmt.Errorf("base_url is required")
	}
	return nil
}
