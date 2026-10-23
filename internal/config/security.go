// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"

	"github.com/promptgate-ai/promptgate/internal/netguard"
)

// Security holds gateway-wide protections.
type Security struct {
	SSRF SSRF `yaml:"ssrf"`
}

// SSRF limits where outbound requests may go. APIs and OAuth URLs only
// reach public addresses unless an API is private or the destination is
// on Allow.
type SSRF struct {
	// Allow lists exceptions: IPs, CIDRs and exact host names.
	Allow []string `yaml:"allow,omitempty"`
	// MCP applies the check to remote MCP servers too; off by default,
	// since many run on localhost.
	MCP bool `yaml:"mcp,omitempty"`
}

func (s Security) validate() []error {
	var errs []error
	for _, a := range s.SSRF.Allow {
		if kind, _ := netguard.ParseAllow(a); kind == netguard.AllowInvalid {
			errs = append(errs, fmt.Errorf("security.ssrf.allow: %q is not an IP, CIDR or host name", a))
		}
	}
	return errs
}

// Guard returns the SSRF guard for these settings; private skips the
// address check (an API marked private).
func (s SSRF) Guard(private bool) *netguard.Guard {
	if private {
		return nil
	}
	g, err := netguard.New(s.Allow)
	if err != nil { // validated on load
		g, _ = netguard.New(nil)
	}
	return g
}
