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
	AIGateway Surface `yaml:"ai_gateway"`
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
}

func (s Surfaces) validate() []error {
	m := s.AIGateway.Mount
	switch {
	case !strings.HasPrefix(m, "/") || m == "/" || strings.HasSuffix(m, "/"):
		return []error{fmt.Errorf("surfaces.ai_gateway.mount: %q must be a path like /gw, without a trailing slash", m)}
	case strings.ContainsAny(m, "{}* \t?#"):
		return []error{fmt.Errorf("surfaces.ai_gateway.mount: %q may not contain wildcards, spaces, ? or #", m)}
	case m == "/v1" || strings.HasPrefix(m, "/v1/") || m == "/healthz":
		return []error{fmt.Errorf("surfaces.ai_gateway.mount: %q is taken by the agent proxy", m)}
	}
	return nil
}
