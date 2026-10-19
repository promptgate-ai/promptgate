// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package clientip

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestFrom(t *testing.T) {
	trusted, err := ParsePrefixes([]string{"10.0.0.0/8", "127.0.0.1", "::1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		remote string
		xff    []string
		want   string
	}{
		{"203.0.113.7:5000", nil, "203.0.113.7"},
		// An untrusted peer's header is ignored: it could say anything.
		{"203.0.113.7:5000", []string{"10.0.0.1"}, "203.0.113.7"},
		{"127.0.0.1:80", []string{"198.51.100.4"}, "198.51.100.4"},
		// Read from the right: the client's own entries are not believed.
		{"10.0.0.2:80", []string{"6.6.6.6, 198.51.100.4, 10.0.0.9"}, "198.51.100.4"},
		{"10.0.0.2:80", []string{"6.6.6.6", "198.51.100.4,10.0.0.9"}, "198.51.100.4"},
		{"[::1]:80", []string{"[2001:db8::5]:443"}, "2001:db8::5"},
		{"[::ffff:10.0.0.2]:80", []string{"::ffff:198.51.100.4"}, "198.51.100.4"},
		{"10.0.0.2:80", nil, "10.0.0.2"},
		{"10.0.0.2:80", []string{"10.0.0.3"}, "10.0.0.3"},
		{"10.0.0.2:80", []string{"198.51.100.4, junk"}, "invalid IP"},
		{"not an address", nil, "invalid IP"},
	} {
		r := &http.Request{RemoteAddr: c.remote, Header: http.Header{}}
		for _, h := range c.xff {
			r.Header.Add("X-Forwarded-For", h)
		}
		if got := From(r, trusted).String(); got != c.want {
			t.Errorf("%s %v: got %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}

func TestParsePrefixes(t *testing.T) {
	got, err := ParsePrefixes([]string{" 10.1.2.3/8 ", "::ffff:1.2.3.4", "2001:db8::1"})
	if err != nil || got[0].String() != "10.0.0.0/8" || got[1].String() != "1.2.3.4/32" || got[2].String() != "2001:db8::1/128" {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"10.0.0.0/33", "office", ""} {
		if _, err := ParsePrefixes([]string{bad}); err == nil || !strings.Contains(err.Error(), "is not an IP or CIDR") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if !Contains(got, netip.MustParseAddr("::ffff:10.9.9.9")) || Contains(got, netip.MustParseAddr("11.0.0.1")) {
		t.Error("Contains")
	}
}
