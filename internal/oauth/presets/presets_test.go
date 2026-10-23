// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package presets

import (
	"net/url"
	"strings"
	"testing"
)

func TestCatalogue(t *testing.T) {
	if n := len(Names()); n != 30 {
		t.Fatalf("%d presets, want the 30 of v1", n)
	}
	for _, p := range All() {
		cfg := map[string]string{}
		for f := range p.Fields {
			cfg[f] = sample(f)
		}
		if err := p.Check(cfg); err != nil {
			t.Errorf("%s: sample config: %v", p.Name, err)
		}
		r := p.Resolve(cfg)
		for what, u := range map[string]string{"authorize_url": r.AuthorizeURL, "token_url": r.TokenURL,
			"refresh_url": r.RefreshURL, "revoke_url": r.RevokeURL, "api_url": r.APIURL} {
			if u == "" && (what == "refresh_url" || what == "revoke_url") {
				continue
			}
			pu, err := url.Parse(u)
			if err != nil || pu.Scheme != "https" || pu.Host == "" || strings.ContainsAny(u, "{}") {
				t.Errorf("%s: %s %q", p.Name, what, u)
			}
		}
		if p.Title == "" || p.Category == "" || p.Docs == "" || (p.TokenAuth != AuthPost && p.TokenAuth != AuthBasic) {
			t.Errorf("%s: incomplete %+v", p.Name, p)
		}
		// Every field is used somewhere: v1 collected Mailchimp's dc and
		// Pipedrive's domain and used neither.
		for f := range p.Fields {
			all := p.AuthorizeURL + p.TokenURL + p.RevokeURL + p.APIURL
			if !strings.Contains(all, "{"+f+"}") {
				t.Errorf("%s: field %s is used by no URL", p.Name, f)
			}
		}
	}
}

func sample(field string) string {
	switch field {
	case "domain":
		return "acme.example.com"
	case "dc":
		return "us21"
	case "tenant_id":
		return "contoso.onmicrosoft.com"
	}
	return "acme"
}

func TestQuirks(t *testing.T) {
	for name, want := range map[string]struct {
		pkce bool
		auth string
	}{
		"airtable": {true, AuthBasic}, "gitlab": {true, AuthPost}, "notion": {true, AuthBasic},
		"zoom": {true, AuthBasic}, "bitbucket": {true, AuthBasic}, "stripe": {false, AuthPost}, "github": {true, AuthPost},
	} {
		p, _ := Get(name)
		if p.PKCE != want.pkce || p.TokenAuth != want.auth {
			t.Errorf("%s: pkce %v auth %s, want %+v", name, p.PKCE, p.TokenAuth, want)
		}
	}
	g, _ := Get("google")
	if g.Params["access_type"] != "offline" || g.Scope(g.Scopes) != "openid email profile" {
		t.Errorf("google = %+v", g)
	}
	s, _ := Get("slack")
	if s.Scope([]string{"a", "b"}) != "a,b" {
		t.Error("slack joins scopes with commas")
	}
	f, _ := Get("figma")
	if f.RefreshURL == "" || f.RefreshURL == f.TokenURL {
		t.Error("figma refreshes elsewhere")
	}
}

func TestCheck(t *testing.T) {
	z, _ := Get("zendesk")
	for _, bad := range []map[string]string{
		{}, {"subdomain": ""}, {"subdomain": "evil.com/x"}, {"subdomain": "acme", "extra": "x"}, {"subdomain": "-x"},
	} {
		if err := z.Check(bad); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
	if got := z.Resolve(map[string]string{"subdomain": "acme"}).TokenURL; got != "https://acme.zendesk.com/oauth/tokens" {
		t.Errorf("token url = %s", got)
	}
	gh, _ := Get("github")
	if err := gh.Check(map[string]string{"x": "y"}); err == nil {
		t.Error("github has no fields")
	}
}
