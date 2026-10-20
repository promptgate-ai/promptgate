// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"strings"
	"time"
)

// DefaultUIListen is where the web UI listens unless ui.mount puts it
// on the gateway's own port.
const DefaultUIListen = "127.0.0.1:7879"

// DefaultUISessionTTL is how long a signed-in browser may stay idle.
const DefaultUISessionTTL = Duration(12 * time.Hour)

// UI configures the embedded web UI.
type UI struct {
	// Enabled serves the UI (default) or not.
	Enabled *bool `yaml:"enabled"`
	// Listen is the UI's own host:port, apart from API traffic.
	Listen string `yaml:"listen"`
	// Mount serves the UI on the gateway's port under this path (e.g.
	// /ui) instead of on Listen.
	Mount string `yaml:"mount"`
	// SessionTTL ends a sign-in after this much inactivity; a session
	// never lasts longer than seven days.
	SessionTTL Duration `yaml:"session_ttl"`
	// SecureCookies marks the session cookie Secure — set it when the UI
	// is reached over HTTPS (e.g. behind a TLS-terminating proxy).
	SecureCookies bool `yaml:"secure_cookies"`
}

// On reports whether the UI is served.
func (u UI) On() bool { return u.Enabled == nil || *u.Enabled }

func (u *UI) applyDefaults() {
	if u.Listen == "" {
		u.Listen = DefaultUIListen
	}
	if u.SessionTTL == 0 {
		u.SessionTTL = DefaultUISessionTTL
	}
}

func (c *Config) validateUI() []error {
	u := c.UI
	if !u.On() {
		return nil
	}
	if u.SessionTTL < Duration(5*time.Minute) || u.SessionTTL > Duration(7*24*time.Hour) {
		return []error{fmt.Errorf("ui.session_ttl: %s must be between 5m and 7d", u.SessionTTL)}
	}
	if u.Mount == "" {
		if err := validateListen(u.Listen); err != nil {
			return []error{fmt.Errorf("ui.listen: %w", err)}
		}
		if u.Listen == c.Server.Listen && !strings.HasSuffix(u.Listen, ":0") { // :0 picks a free port
			return []error{fmt.Errorf("ui.listen: %q is the gateway's own address — use ui.mount to share its port", u.Listen)}
		}
		return nil
	}
	m, gw := u.Mount, c.Surfaces.AIGateway.Mount
	switch {
	case !strings.HasPrefix(m, "/") || m == "/" || strings.HasSuffix(m, "/"):
		return []error{fmt.Errorf("ui.mount: %q must be a path like /ui, without a trailing slash", m)}
	case strings.ContainsAny(m, "{}* \t?#"):
		return []error{fmt.Errorf("ui.mount: %q may not contain wildcards, spaces, ? or #", m)}
	case m == "/v1" || strings.HasPrefix(m, "/v1/") || m == "/healthz":
		return []error{fmt.Errorf("ui.mount: %q is taken by the agent proxy", m)}
	case m == gw || strings.HasPrefix(m, gw+"/") || strings.HasPrefix(gw, m+"/"):
		return []error{fmt.Errorf("ui.mount: %q overlaps surfaces.ai_gateway.mount %q", m, gw)}
	}
	return nil
}
