// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"
	"fmt"
	"net/netip"

	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

// ipAllowlist admits requests from listed addresses only — "this key
// works from the office network". The client address honours
// server.trusted_proxies.
type ipAllowlist struct {
	Allow []string `yaml:"allow"` // IPs and CIDRs; empty allows all not denied
	Deny  []string `yaml:"deny"`  // always refused, even when allowed

	allow, deny []netip.Prefix
}

func newIPAllowlist(settings map[string]any) (any, error) {
	l := &ipAllowlist{}
	if err := guard.Decode(settings, l); err != nil {
		return nil, err
	}
	if len(l.Allow) == 0 && len(l.Deny) == 0 {
		return nil, errors.New("set allow, deny or both")
	}
	var err error
	if l.allow, err = clientip.ParsePrefixes(l.Allow); err != nil {
		return nil, fmt.Errorf("allow: %w", err)
	}
	if l.deny, err = clientip.ParsePrefixes(l.Deny); err != nil {
		return nil, fmt.Errorf("deny: %w", err)
	}
	return l, nil
}

func (l *ipAllowlist) Precheck(r *guard.Request) (kind, msg string) {
	switch {
	case !r.IP.IsValid():
		return "unknown_ip", "Request blocked: the client address can't be determined."
	case clientip.Contains(l.deny, r.IP):
		return "ip_denied", "Request blocked: requests from " + r.IP.String() + " are not allowed."
	case len(l.allow) > 0 && !clientip.Contains(l.allow, r.IP):
		return "ip_not_allowed", "Request blocked: requests from " + r.IP.String() + " are not allowed."
	}
	return "", ""
}
