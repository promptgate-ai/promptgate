// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/oauth/oauthtest"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestOAuthCallback(t *testing.T) {
	as := oauthtest.New()
	t.Cleanup(as.Close)
	h := newHarness(t, "/ui")
	cfg := config.Default()
	cfg.Security.SSRF.Allow = []string{"127.0.0.1"}
	cfg.OAuth.Connections = map[string]config.OAuthConnection{"app": {ClientID: as.ClientID, ClientSecret: as.ClientSecret,
		AuthorizeURL: as.URL + "/authorize", TokenURL: as.URL + "/token"}}
	h.setConfig(cfg)
	st, err := store.OpenOAuth(h.db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secretbox.Load(t.TempDir(), func(string) string { return "" })
	h.u.opts.OAuth = oauth.New(oauth.Options{Config: func() *config.Config { return h.snap.Config }, Store: st, Box: box})

	// The provider's redirect lands on a page that bounces on, same-site.
	res, body := h.do("GET", "/ui/oauth/callback?state=s&code=c&evil=x", nil, nil)
	if res.StatusCode != 200 || !strings.Contains(body, `url=/ui/oauth/complete?code=c&amp;state=s`) || strings.Contains(body, "evil") ||
		res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("bounce: %d %s", res.StatusCode, body)
	}
	// Signed out, completing asks to sign in first and comes back.
	if res, _ := h.do("GET", "/ui/oauth/complete?state=s&code=c", nil, nil); res.StatusCode != http.StatusSeeOther ||
		!strings.Contains(res.Header.Get("Location"), "/login?next=") {
		t.Errorf("signed out: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	c := h.signIn("admin", testPassword)
	link, err := h.u.opts.OAuth.Begin(context.Background(), "app", "ui:admin", "http://127.0.0.1:7879/ui/oauth/callback")
	if err != nil {
		t.Fatal(err)
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, _ := url.Parse(resp.Header.Get("Location"))
	res, body = h.do("GET", "/ui/oauth/complete?"+back.RawQuery, c, nil)
	if res.StatusCode != 200 || !strings.Contains(body, "app is connected") {
		t.Fatalf("complete: %d %s", res.StatusCode, body)
	}
	if res, body := h.do("GET", "/ui/oauth/complete?"+back.RawQuery, c, nil); res.StatusCode != 400 || !strings.Contains(body, "unknown or expired") {
		t.Errorf("replayed: %d %s", res.StatusCode, body)
	}
	if tok, err := h.u.opts.OAuth.Token(context.Background(), "app"); err != nil || !as.Valid(tok.Access) {
		t.Errorf("token: %v", err)
	}
}
