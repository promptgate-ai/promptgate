// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/promptgate-ai/promptgate/internal/clientip"
)

// Validate checks the structural rules of a config. Provider names are
// resolved against the catalogue by the provider package, not here.
func (c *Config) Validate() error {
	var errs []error
	if c.Version != SchemaVersion {
		errs = append(errs, fmt.Errorf("version: unsupported %d (this build reads %d)", c.Version, SchemaVersion))
	}
	if err := validateListen(c.Server.Listen); err != nil {
		errs = append(errs, fmt.Errorf("server.listen: %w", err))
	}
	switch c.Auth.Mode {
	case AuthAuto, AuthPassthrough, AuthKeys:
	default:
		errs = append(errs, fmt.Errorf("auth.mode: %q is not one of auto, passthrough, keys", c.Auth.Mode))
	}
	if c.DefaultProvider == "" {
		errs = append(errs, errors.New("default_provider: must not be empty"))
	}
	names := make([]string, 0, len(c.Providers))
	for name := range c.Providers {
		names = append(names, name)
	}
	sort.Strings(names) // stable error order
	for _, name := range names {
		if err := c.Providers[name].validate(); err != nil {
			errs = append(errs, fmt.Errorf("providers.%s: %w", name, err))
		}
	}
	errs = append(errs, validateKeys(c.Keys)...)
	errs = append(errs, validateModels(c.Models)...)
	errs = append(errs, c.Limits.validate()...)
	errs = append(errs, c.validateBudgets()...)
	errs = append(errs, c.validateMetrics()...)
	errs = append(errs, c.Users.validate()...)
	errs = append(errs, c.validateRequiredUsers()...)
	errs = append(errs, c.Guardrails.validate(c.Models, c.Endpoints)...)
	errs = append(errs, c.validateEndpoints()...)
	errs = append(errs, c.Surfaces.validate()...)
	errs = append(errs, c.validateMCP()...)
	errs = append(errs, c.validateAPIs()...)
	errs = append(errs, c.Security.validate()...)
	errs = append(errs, c.validateOAuth()...)
	errs = append(errs, c.validateUI()...)
	errs = append(errs, c.validateWebhooks()...)
	errs = append(errs, c.validateTelemetry()...)
	if err := c.Audit.validate(); err != nil {
		errs = append(errs, err)
	}
	if err := c.Anomalies.validate(); err != nil {
		errs = append(errs, err)
	}
	if c.Cache.MaxBytes < 0 {
		errs = append(errs, errors.New("cache.max_bytes: must not be negative"))
	}
	if c.Sessions.Max < 0 {
		errs = append(errs, errors.New("sessions.max: must not be negative"))
	}
	for key, p := range c.Pricing {
		if !strings.Contains(key, "/") {
			errs = append(errs, fmt.Errorf("pricing.%s: key must be provider/model", key))
		}
		if p.Input < 0 || p.Output < 0 || p.CacheRead < 0 || p.CacheWrite < 0 {
			errs = append(errs, fmt.Errorf("pricing.%s: prices must not be negative", key))
		}
	}
	if c.Server.MaxBodyBytes < 1024 {
		errs = append(errs, errors.New("server.max_body_bytes: must be at least 1024"))
	}
	if _, err := clientip.ParsePrefixes(c.Server.TrustedProxies); err != nil {
		errs = append(errs, fmt.Errorf("server.trusted_proxies: %w", err))
	}
	switch c.Logging.Console {
	case ConsoleAuto, ConsoleOn, ConsoleOff:
	default:
		errs = append(errs, fmt.Errorf("logging.console: %q is not one of auto, on, off", c.Logging.Console))
	}
	if c.Logging.Retention < 0 || c.Logging.StatsRetention < 0 {
		errs = append(errs, errors.New("logging.retention, logging.stats_retention: must not be negative"))
	}
	return errors.Join(errs...)
}

func validateListen(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%q is not host:port", addr)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("invalid port %q", port)
	}
	return nil
}

func (p Provider) validate() error {
	switch p.Type {
	case "", "openai", "anthropic", "openai-compatible", "gemini", "cohere":
	default:
		return fmt.Errorf("type %q is not one of openai, anthropic, openai-compatible, gemini, cohere", p.Type)
	}
	if p.BaseURL != "" {
		u, err := url.Parse(p.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("base_url %q must be an absolute http(s) URL", p.BaseURL)
		}
	}
	if p.Timeout < 0 {
		return errors.New("timeout must not be negative")
	}
	return nil
}

func validateKeys(keys []Key) []error {
	var errs []error
	seen := map[string]bool{}
	for i, k := range keys {
		switch {
		case k.Name == "":
			errs = append(errs, fmt.Errorf("keys[%d]: name is required", i))
		case seen[k.Name]:
			errs = append(errs, fmt.Errorf("keys[%d]: duplicate name %q", i, k.Name))
		default:
			if err := checkKeyName(k.Name); err != nil {
				errs = append(errs, fmt.Errorf("keys[%d] %q: %w", i, k.Name, err))
			}
		}
		seen[k.Name] = true
		if !validKeyHash(k.Hash) {
			errs = append(errs, fmt.Errorf("keys[%d] (%s): hash must be sha256:<64 hex chars>", i, k.Name))
		}
		if err := k.Users.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("keys[%d] (%s): users: %w", i, k.Name, err))
		}
		if err := k.Control.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("keys[%d] (%s): control: %w", i, k.Name, err))
		}
		if err := validateAccess(k.Access); err != nil {
			errs = append(errs, fmt.Errorf("keys[%d] (%s): access: %w", i, k.Name, err))
		}
		if err := k.Approve.ValidateApprove(); err != nil {
			errs = append(errs, fmt.Errorf("keys[%d] (%s): approve: %w", i, k.Name, err))
		}
	}
	return errs
}

func validKeyHash(h string) bool {
	hexPart, ok := strings.CutPrefix(h, "sha256:")
	if !ok || len(hexPart) != 64 {
		return false
	}
	_, err := hex.DecodeString(hexPart)
	return err == nil
}

// reservedParams are structural fields an alias may not override.
var reservedParams = map[string]bool{"model": true, "messages": true, "stream": true, "input": true, "system": true}

func validateModels(models map[string]Model) []error {
	var errs []error
	for _, name := range sortedKeys(models) {
		m := models[name]
		if !validAlias(name) {
			errs = append(errs, fmt.Errorf("models.%s: name must be letters, digits, '.', '_' or '-'", name))
		}
		if m.Provider == "" || m.Model == "" {
			errs = append(errs, fmt.Errorf("models.%s: provider and model are required", name))
		}
		for p := range m.Params {
			if reservedParams[p] {
				errs = append(errs, fmt.Errorf("models.%s.params: %q is set by the request, not by an alias", name, p))
			}
		}
		for i, f := range m.Fallbacks {
			if strings.TrimSpace(f) == "" || f == name {
				errs = append(errs, fmt.Errorf("models.%s.fallbacks[%d]: must name another alias or provider:model", name, i))
			}
		}
		if _, err := ParseTrigger(m.FallbackOn); err != nil {
			errs = append(errs, fmt.Errorf("models.%s.%w", name, err))
		}
	}
	return errs
}

func validAlias(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		ok := r == '_' || r == '-' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !ok || (i == 0 && (r == '.' || r == '-')) {
			return false
		}
	}
	return true
}

// sortedKeys gives maps a stable error order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// MaxKeyName is the longest key name, in characters.
const MaxKeyName = 128

// checkKeyName refuses names that would forge or hide text where key
// names show up — request log, audit trail, metrics labels, webhook
// events: control characters (line breaks, NUL), format characters
// (zero-width, bidirectional overrides), spaces at either end, and
// names longer than MaxKeyName.
func checkKeyName(name string) error {
	switch {
	case utf8.RuneCountInString(name) > MaxKeyName:
		return fmt.Errorf("name: at most %d characters", MaxKeyName)
	case strings.TrimSpace(name) != name:
		return errors.New("name: no spaces at the start or end")
	case !utf8.ValidString(name):
		return errors.New("name: not valid UTF-8")
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return fmt.Errorf("name: no control or invisible characters (found %U)", r)
		}
	}
	return nil
}
