// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
)

func TestOAuthLoad(t *testing.T) {
	body := `oauth:
  redirect_url: https://gw.example.com/ui/oauth/callback
  connections:
    github:
      preset: github
      client_id: ${GH_ID}
      client_secret: ${GH_SECRET}
    zendesk:
      preset: zendesk
      client_id: z
      config: { subdomain: acme }
      scopes: [read, write]
      pkce: false
    billing:
      grant: client_credentials
      token_url: https://auth.example.com/token
      client_id: svc
      client_secret: s3cret
      token_auth: basic
      params: { audience: https://billing.example.com }
`
	cfg, _, err := Load(Options{Path: write(t, body), Getenv: env(map[string]string{"GH_ID": "Iv1.abc", "GH_SECRET": "shh"})})
	if err != nil {
		t.Fatal(err)
	}
	gh := cfg.OAuth.Connections["github"].Resolve()
	if gh.ClientID != "Iv1.abc" || gh.ClientSecret != "shh" || gh.TokenURL != "https://github.com/login/oauth/access_token" ||
		gh.RefreshURL != gh.TokenURL || gh.Grant != GrantAuthorizationCode || !*gh.PKCE || gh.TokenAuth != "post" ||
		gh.ScopeString() != "read:user repo" {
		t.Errorf("github = %+v", gh)
	}
	z := cfg.OAuth.Connections["zendesk"].Resolve()
	if z.AuthorizeURL != "https://acme.zendesk.com/oauth/authorizations/new" || *z.PKCE || z.ScopeString() != "read write" {
		t.Errorf("zendesk = %+v", z)
	}
	b := cfg.OAuth.Connections["billing"].Resolve()
	if b.Grant != GrantClientCredentials || b.TokenAuth != "basic" || b.Params["audience"] == "" || b.RefreshURL != b.TokenURL {
		t.Errorf("billing = %+v", b)
	}
	g, _, err := Load(Options{Path: write(t, "oauth:\n  connections:\n    g: { preset: google, client_id: x, params: { hd: example.com } }\n")})
	if err != nil {
		t.Fatal(err)
	}
	if p := g.OAuth.Connections["g"].Resolve().Params; p["access_type"] != "offline" || p["hd"] != "example.com" {
		t.Errorf("google params = %v", p)
	}
}

func TestOAuthInvalid(t *testing.T) {
	conn := func(fields string) string { return "oauth:\n  connections:\n    x: { " + fields + " }\n" }
	bad := map[string]string{
		`preset "nope" is unknown`:                    conn("preset: nope, client_id: a"),
		"config.subdomain is required":                conn("preset: zendesk, client_id: a"),
		"doesn't match":                               conn("preset: zendesk, client_id: a, config: { subdomain: \"evil.com/x\" }"),
		"config fills a preset's fields":              conn("client_id: a, token_url: https://a.example/t, authorize_url: https://a.example/a, config: { a: b }"),
		"authorize_url is required without a preset":  conn("client_id: a, token_url: https://a.example/t"),
		"token_url is required without a preset":      conn("client_id: a, authorize_url: https://a.example/a"),
		"client_id is required":                       conn("preset: github"),
		"client_credentials needs client_secret":      conn("grant: client_credentials, client_id: a, token_url: https://a.example/t"),
		`grant: "password" is not one of`:             conn("grant: password, preset: github, client_id: a"),
		"tokens travel only over https":               conn("client_id: a, token_url: http://auth.example.com/t, authorize_url: https://a.example/a"),
		`token_auth: "jwt" is not one of post, basic`: conn("preset: github, client_id: a, token_auth: jwt"),
		"params.redirect_uri is set by PromptGate":    conn("preset: github, client_id: a, params: { redirect_uri: x }"),
		`scopes: "a b" is not one scope`:              conn("preset: github, client_id: a, scopes: [\"a b\"]"),
		"oauth.redirect_url":                          "oauth:\n  redirect_url: ftp://x/\n",
		"oauth.connections.X: name must be lowercase": "oauth:\n  connections:\n    X: { preset: github, client_id: a }\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", body, err, want)
		}
	}
	// A local test provider may use http.
	if _, _, err := Load(Options{Path: write(t, conn("client_id: a, token_url: http://127.0.0.1:9/t, authorize_url: http://localhost:9/a"))}); err != nil {
		t.Errorf("loopback http: %v", err)
	}
}

func TestOAuthRedirect(t *testing.T) {
	c := Default()
	if got := c.OAuthRedirect(); got != "http://127.0.0.1:7879/oauth/callback" {
		t.Errorf("default = %s", got)
	}
	c.UI.Mount, c.Server.Listen = "/ui", "0.0.0.0:8080"
	if got := c.OAuthRedirect(); got != "http://127.0.0.1:8080/ui/oauth/callback" {
		t.Errorf("mounted = %s", got)
	}
	c.OAuth.RedirectURL = "https://gw.example.com/ui/oauth/callback"
	if got := c.OAuthRedirect(); got != c.OAuth.RedirectURL {
		t.Errorf("explicit = %s", got)
	}
}

func TestOAuthRefs(t *testing.T) {
	conns := "oauth:\n  connections:\n    gh: { preset: github, client_id: a }\n    z: { preset: zendesk, client_id: a, config: { subdomain: acme } }\n" +
		"    raw: { client_id: a, token_url: https://a.example/t, authorize_url: https://a.example/a }\n"
	cfg, _, err := Load(Options{Path: write(t, conns+"apis:\n  github: { oauth: gh }\n  zd: { oauth: z }\n  own: { oauth: gh, url: https://ghe.example.com/api/v3 }\n"+
		"mcp:\n  servers:\n    jira: { url: https://mcp.example.com/mcp, oauth: raw }\n")})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIs["github"].URL != "https://api.github.com" || cfg.APIs["zd"].URL != "https://acme.zendesk.com/api/v2" ||
		cfg.APIs["own"].URL != "https://ghe.example.com/api/v3" || cfg.MCP.Servers["jira"].OAuth != "raw" {
		t.Errorf("apis = %+v", cfg.APIs)
	}
	for want, body := range map[string]string{
		`apis.x: oauth: unknown connection "nope"`:  "apis:\n  x: { url: https://a.example, oauth: nope }\n",
		"oauth and an Authorization header exclude": conns + "apis:\n  x: { oauth: gh, headers: { set: { authorization: x } } }\n",
		"apis.x: url": conns + "apis:\n  x: { oauth: raw }\n",
		`mcp.servers.x: oauth: unknown connection "nope"`: "mcp:\n  servers:\n    x: { url: https://a.example/mcp, oauth: nope }\n",
		"headers and oauth are for remote servers":        conns + "mcp:\n  servers:\n    x: { command: node, oauth: gh }\n",
	} {
		_, _, err := Load(Options{Path: write(t, body)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", body, err, want)
		}
	}
}
