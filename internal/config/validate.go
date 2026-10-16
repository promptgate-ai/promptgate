// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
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
	if c.Logging.Retention < 0 {
		errs = append(errs, errors.New("logging.retention: must not be negative"))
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
	case "", "openai", "anthropic", "openai-compatible":
	default:
		return fmt.Errorf("type %q is not one of openai, anthropic, openai-compatible", p.Type)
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
