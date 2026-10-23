// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package netguard keeps outbound requests away from internal networks
// (SSRF): loopback, private and link-local ranges, cloud metadata
// addresses and everything else that isn't a public unicast address.
//
// The check runs when a connection is dialled, on the address actually
// connected to — after DNS, for every connection — so a host name that
// resolves to a public address at check time and to 127.0.0.1 a moment
// later (DNS rebinding) is still refused.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"
)

// BlockedError reports a refused destination.
type BlockedError struct {
	Host string     // the host name or address that was asked for
	Addr netip.Addr // the address it resolved to; invalid when unknown
}

func (e *BlockedError) Error() string {
	if e.Addr.IsValid() && e.Addr.String() != e.Host {
		return fmt.Sprintf("destination %s (%s) is not a public address", e.Host, e.Addr)
	}
	return fmt.Sprintf("destination %s is not a public address", e.Host)
}

// IsBlocked reports whether err (or an error it wraps) is a BlockedError.
func IsBlocked(err error) bool {
	var b *BlockedError
	return errors.As(err, &b)
}

// Guard decides which destinations may be dialled. The zero Guard
// allows public addresses only; a nil *Guard allows everything.
type Guard struct {
	prefixes []netip.Prefix
	hosts    map[string]bool
}

// New builds a guard with an allowlist of exceptions: IPs, CIDRs and
// exact host names ("intranet.example.com", case-insensitive).
func New(allow []string) (*Guard, error) {
	g := &Guard{}
	for _, s := range allow {
		s = strings.TrimSpace(s)
		switch kind, p := ParseAllow(s); kind {
		case AllowPrefix:
			g.prefixes = append(g.prefixes, p)
		case AllowHost:
			if g.hosts == nil {
				g.hosts = map[string]bool{}
			}
			g.hosts[strings.ToLower(strings.TrimSuffix(s, "."))] = true
		default:
			return nil, fmt.Errorf("%q is not an IP, CIDR or host name", s)
		}
	}
	return g, nil
}

// Allow kinds returned by ParseAllow.
const (
	AllowInvalid = iota
	AllowPrefix
	AllowHost
)

// ParseAllow classifies one allowlist entry.
func ParseAllow(s string) (kind int, p netip.Prefix) {
	if strings.Contains(s, "/") {
		if p, err := netip.ParsePrefix(s); err == nil {
			return AllowPrefix, p.Masked()
		}
		return AllowInvalid, p
	}
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return AllowPrefix, netip.PrefixFrom(a, a.BitLen())
	}
	if validHost(s) {
		return AllowHost, p
	}
	return AllowInvalid, p
}

// AllowsHost reports whether a host name is on the allowlist; its
// addresses are then not checked.
func (g *Guard) AllowsHost(host string) bool {
	if g == nil {
		return true
	}
	return g.hosts[strings.ToLower(strings.TrimSuffix(host, "."))]
}

// AllowsAddr reports whether an address may be dialled.
func (g *Guard) AllowsAddr(a netip.Addr) bool {
	if g == nil {
		return true
	}
	a = a.Unmap()
	for _, p := range g.prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return Public(a)
}

// DialContext wraps a dialer: allowlisted host names dial as usual,
// everything else is checked on the resolved address of each attempt.
func (g *Guard) DialContext(d *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if g == nil {
		return d.DialContext
	}
	checked := *d
	checked.Control = g.control
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err == nil && g.AllowsHost(host) {
			return d.DialContext(ctx, network, addr)
		}
		c, err := checked.DialContext(ctx, network, addr)
		if err != nil {
			var b *BlockedError
			if errors.As(err, &b) {
				b.Host = host
				return nil, b
			}
		}
		return c, err
	}
}

// control runs after DNS, right before connect(2).
func (g *Guard) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return &BlockedError{Host: address}
	}
	if !g.AllowsAddr(ap.Addr()) {
		return &BlockedError{Host: ap.Addr().String(), Addr: ap.Addr()}
	}
	return nil
}

// Resolver looks up host addresses; *net.Resolver satisfies it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// CheckHost resolves a host and refuses it when any of its addresses
// is not allowed. Used where the connection goes to someone else — an
// HTTP proxy from the environment — and the dial-time check can't see
// the destination. Weaker than DialContext: the proxy resolves again.
func (g *Guard) CheckHost(ctx context.Context, r Resolver, host string) error {
	if g == nil || g.AllowsHost(host) {
		return nil
	}
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		if !g.AllowsAddr(a) {
			return &BlockedError{Host: host, Addr: a}
		}
		return nil
	}
	if r == nil {
		r = net.DefaultResolver
	}
	addrs, err := r.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if !g.AllowsAddr(a) {
			return &BlockedError{Host: host, Addr: a}
		}
	}
	return nil
}

func validHost(s string) bool {
	s = strings.TrimSuffix(s, ".")
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}
