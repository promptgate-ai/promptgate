// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"strings"
)

// DefaultGatewayMount is where AI Gateway endpoints are served.
const DefaultGatewayMount = "/gw"

// Surfaces places the gateway's surfaces in the URL space. The agent
// proxy always serves the provider API paths (/v1/…).
type Surfaces struct {
	AIGateway  Surface `yaml:"ai_gateway"`
	MCPGateway Surface `yaml:"mcp_gateway"`
}

// Surface is one mounted surface.
type Surface struct {
	// Mount is the path prefix, e.g. /gw: endpoints answer on
	// /gw/{name}.
	Mount string `yaml:"mount"`
}

func (s *Surfaces) applyDefaults() {
	if s.AIGateway.Mount == "" {
		s.AIGateway.Mount = DefaultGatewayMount
	}
	if s.MCPGateway.Mount == "" {
		s.MCPGateway.Mount = DefaultMCPMount
	}
}

func (s Surfaces) validate() []error {
	var errs []error
	for _, m := range []struct{ field, mount, example string }{
		{"surfaces.ai_gateway.mount", s.AIGateway.Mount, DefaultGatewayMount},
		{"surfaces.mcp_gateway.mount", s.MCPGateway.Mount, DefaultMCPMount},
	} {
		if err := validateMount(m.mount, m.example); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", m.field, err))
		}
	}
	if len(errs) == 0 && overlaps(s.AIGateway.Mount, s.MCPGateway.Mount) {
		errs = append(errs, fmt.Errorf("surfaces.mcp_gateway.mount: %q overlaps surfaces.ai_gateway.mount %q",
			s.MCPGateway.Mount, s.AIGateway.Mount))
	}
	return errs
}

// validateMount checks a surface's path prefix.
func validateMount(m, example string) error {
	switch {
	case !strings.HasPrefix(m, "/") || m == "/" || strings.HasSuffix(m, "/"):
		return fmt.Errorf("%q must be a path like %s, without a trailing slash", m, example)
	case strings.ContainsAny(m, "{}* \t?#"):
		return fmt.Errorf("%q may not contain wildcards, spaces, ? or #", m)
	case m == "/v1" || strings.HasPrefix(m, "/v1/") || m == "/healthz":
		return fmt.Errorf("%q is taken by the agent proxy", m)
	}
	return nil
}

// overlaps reports whether one mount equals or contains the other.
func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
