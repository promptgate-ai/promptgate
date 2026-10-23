// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestPublic(t *testing.T) {
	blocked := []string{
		"0.0.0.0", "0.1.2.3", "127.0.0.1", "127.255.255.254", "10.0.0.1", "172.16.5.4", "192.168.1.1",
		"169.254.169.254", "169.254.0.1", "100.64.0.1", "100.127.255.255", "192.0.0.170", "192.0.2.1",
		"198.18.0.1", "198.51.100.7", "203.0.113.9", "224.0.0.1", "239.255.255.250", "240.0.0.1",
		"255.255.255.255", "192.88.99.1",
		"::", "::1", "fe80::1", "fc00::1", "fd12:3456::1", "ff02::1", "ff01::1", "2001:db8::1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254", "::ffff:10.1.1.1", "::127.0.0.1",
		"64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "2002:7f00:1::", "2002:a9fe:a9fe::1",
		"2001:0:4136:e378::1", "fec0::1", "64:ff9b:1::1", "100::1", "3fff::1",
		"fd00:ec2::254", // AWS IPv6 metadata
	}
	for _, s := range blocked {
		if Public(netip.MustParseAddr(s)) {
			t.Errorf("%s: public, want blocked", s)
		}
	}
	public := []string{
		"1.1.1.1", "8.8.8.8", "93.184.216.34", "100.63.255.255", "100.128.0.1", "172.32.0.1",
		"2606:4700:4700::1111", "2001:4860:4860::8888", "::ffff:8.8.8.8", "64:ff9b::808:808", "2002:808:808::1",
	}
	for _, s := range public {
		if !Public(netip.MustParseAddr(s)) {
			t.Errorf("%s: blocked, want public", s)
		}
	}
	if Public(netip.Addr{}) {
		t.Error("the zero address is public")
	}
}

func TestGuardAllowlist(t *testing.T) {
	g, err := New([]string{"10.0.5.0/24", "192.168.1.10", "Intranet.Example.com.", "::1"})
	if err != nil {
		t.Fatal(err)
	}
	for s, want := range map[string]bool{
		"10.0.5.77": true, "10.0.6.1": false, "192.168.1.10": true, "192.168.1.11": false,
		"::ffff:10.0.5.1": true, "::1": true, "127.0.0.1": false, "8.8.8.8": true,
	} {
		if got := g.AllowsAddr(netip.MustParseAddr(s)); got != want {
			t.Errorf("AllowsAddr(%s) = %v, want %v", s, got, want)
		}
	}
	if !g.AllowsHost("intranet.example.com") || !g.AllowsHost("INTRANET.example.com.") || g.AllowsHost("example.com") {
		t.Error("host allowlist")
	}
	var nilGuard *Guard
	if !nilGuard.AllowsAddr(netip.MustParseAddr("127.0.0.1")) || !nilGuard.AllowsHost("x") {
		t.Error("a nil guard allows everything")
	}
	for _, bad := range []string{"10.0.0.0/33", "not a host!", "", "-x.com", "a..b"} {
		if _, err := New([]string{bad}); err == nil {
			t.Errorf("New(%q): no error", bad)
		}
	}
}

func TestDialRefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	g, _ := New(nil)
	client := &http.Client{Transport: &http.Transport{DialContext: g.DialContext(&net.Dialer{})}}
	for _, u := range []string{srv.URL, "http://localhost:" + srv.URL[len("http://127.0.0.1:"):]} {
		_, err := client.Get(u)
		if !IsBlocked(err) {
			t.Fatalf("GET %s: %v, want blocked", u, err)
		}
		var b *BlockedError
		errors.As(err, &b)
		if !b.Addr.IsLoopback() || b.Error() == "" {
			t.Errorf("blocked error %+v", b)
		}
	}
	// Allowlisted by host name and by address.
	for _, allow := range []string{"localhost", "127.0.0.0/8", "::1"} {
		g, _ := New([]string{allow, "127.0.0.1"})
		client := &http.Client{Transport: &http.Transport{DialContext: g.DialContext(&net.Dialer{})}}
		resp, err := client.Get(srv.URL)
		if err != nil {
			t.Fatalf("allow %s: %v", allow, err)
		}
		resp.Body.Close()
	}
}

type fakeResolver map[string][]netip.Addr

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, ok := f[host]; ok {
		return a, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func TestCheckHost(t *testing.T) {
	r := fakeResolver{
		"api.example.com": {netip.MustParseAddr("93.184.216.34")},
		"rebind.test":     {netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")},
		"meta.test":       {netip.MustParseAddr("169.254.169.254")},
	}
	g, _ := New([]string{"internal.test"})
	ctx := context.Background()
	for host, blocked := range map[string]bool{
		"api.example.com": false, "rebind.test": true, "meta.test": true, "internal.test": false,
		"127.0.0.1": true, "[::1]": true, "8.8.8.8": false,
	} {
		err := g.CheckHost(ctx, r, host)
		if IsBlocked(err) != blocked || (!blocked && err != nil) {
			t.Errorf("CheckHost(%s) = %v, want blocked=%v", host, err, blocked)
		}
	}
	if err := g.CheckHost(ctx, r, "missing.test"); err == nil || IsBlocked(err) {
		t.Errorf("unresolvable host: %v", err)
	}
}

func FuzzPublic(f *testing.F) {
	for _, s := range []string{"127.0.0.1", "::ffff:10.0.0.1", "64:ff9b::7f00:1", "2002:a9fe:a9fe::", "8.8.8.8"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		a, err := netip.ParseAddr(s)
		if err != nil {
			return
		}
		// Every loopback, private or link-local form must be refused,
		// however it is written.
		u := a.Unmap()
		if (u.IsLoopback() || u.IsPrivate() || u.IsLinkLocalUnicast() || u.IsUnspecified()) && Public(a) {
			t.Fatalf("%s judged public", s)
		}
	})
}
