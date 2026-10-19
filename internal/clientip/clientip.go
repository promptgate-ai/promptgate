// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package clientip finds the address a request came from, also behind
// reverse proxies (nginx, Caddy, a load balancer, Cloudflare).
package clientip

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

// From returns the client's address. The connection's peer is the
// client unless it is one of the trusted proxies; then X-Forwarded-For
// is read from the right — each trusted proxy appended the address it
// received from — and the first address that isn't a trusted proxy is
// the client. Entries left of it were written by the client and are
// never believed. The zero Addr means the address is unknown.
func From(r *http.Request, trusted []netip.Prefix) netip.Addr {
	peer := addr(r.RemoteAddr)
	if !peer.IsValid() || !contains(trusted, peer) {
		return peer
	}
	origin := peer
	hops := r.Header.Values("X-Forwarded-For")
	for i := len(hops) - 1; i >= 0; i-- {
		parts := strings.Split(hops[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			a := addr(strings.TrimSpace(parts[j]))
			if !a.IsValid() {
				return netip.Addr{} // a malformed hop: don't guess
			}
			if !contains(trusted, a) {
				return a
			}
			origin = a
		}
	}
	return origin // only trusted hops: the request started inside, at the first

}

// ParsePrefixes reads IPs and CIDRs: "10.0.0.0/8", "203.0.113.7",
// "2001:db8::/32".
func ParsePrefixes(list []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		s = strings.TrimSpace(s)
		if strings.Contains(s, "/") {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("%q is not an IP or CIDR", s)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IP or CIDR", s)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

// Contains reports whether a lies in one of the prefixes.
func Contains(list []netip.Prefix, a netip.Addr) bool { return contains(list, a) }

func contains(list []netip.Prefix, a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// addr parses "1.2.3.4", "1.2.3.4:5678", "[::1]:80" or "::1".
func addr(s string) netip.Addr {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap()
	}
	if a, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		return a.WithZone("").Unmap()
	}
	return netip.Addr{}
}
