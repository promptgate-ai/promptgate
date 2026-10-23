// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/oauth/oauthtest"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

const apisConfig = `apis:
  github: { oauth: gh }
  billing:
    url: https://billing.example.com
    headers: { set: { Authorization: "Bearer literal-billing-secret", X-Env: "${BILLING}" } }
    private: true
oauth:
  connections:
    gh: { preset: github, client_id: x }
mcp:
  servers:
    linear: { url: "https://mcp.linear.app/mcp", oauth: auto }
`

// withOAuth gives the harness a token store at its database.
func withOAuth(t *testing.T, h *harness) *store.OAuthStore {
	st, err := store.OpenOAuth(h.db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secretbox.Load(t.TempDir(), func(string) string { return "" })
	h.u.opts.OAuth = oauth.New(oauth.Options{Config: func() *config.Config { return h.snap.Config }, Store: st, Box: box})
	return st
}

func TestAPIPages(t *testing.T) {
	h := newHarness(t, "")
	liveConfig(t, h, apisConfig)
	withOAuth(t, h)
	w, err := store.Open(h.db, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Observe(event.Event{Time: time.Now(), Route: "/user/repos", Provider: "github", Model: "GET", Key: "ci", Status: 200,
		Duration: 30 * time.Millisecond, Surface: event.SurfaceAPI})
	w.Close()
	c := h.signIn("admin", testPassword)
	page := mustPage(t, h, c, "/apis")
	for _, want := range []string{"/apis/github", "OAuth gh", "headers Authorization, X-Env", "private", "https://api.github.com"} {
		if !strings.Contains(page, want) {
			t.Errorf("list lacks %q", want)
		}
	}
	page = mustPage(t, h, c, "/apis/github")
	if !strings.Contains(page, "GET /user/repos") || !strings.Contains(page, "not connected") || !strings.Contains(page, "/connections/gh/connect") {
		t.Errorf("detail:\n%.2000s", page)
	}
	if page := mustPage(t, h, c, "/apis/billing"); strings.Contains(page, "literal-billing-secret") || !strings.Contains(page, "${BILLING}") ||
		!strings.Contains(page, "private: no SSRF check") {
		t.Error("billing detail shows a secret or misses the private warning")
	}
	if page := mustPage(t, h, c, "/apis/billing/edit"); !strings.Contains(page, "literal-billing-secret") {
		t.Error("the editor shows the entry as written")
	}
	base := baseRe.FindStringSubmatch(mustPage(t, h, c, "/apis/new"))[1]
	f := url.Values{"csrf": {h.csrf(c)}, "base": {base}, "name": {"jira"}, "content": {"url: https://jira.example.com/rest\nretries: 1\n"}, "action": {"save"}}
	if res, _ := h.do("POST", "/apis/new", c, f); res.Header.Get("Location") != "/apis/jira" || h.snap.Config.APIs["jira"].Retries != 1 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	bad := url.Values{"csrf": {h.csrf(c)}, "base": {baseRe.FindStringSubmatch(mustPage(t, h, c, "/apis/jira/edit"))[1]},
		"content": {"url: ftp://x\n"}, "action": {"save"}}
	if res, body := h.do("POST", "/apis/jira/edit", c, bad); res.StatusCode != 422 || !strings.Contains(body, "absolute http(s) URL") {
		t.Errorf("invalid: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/apis/jira/disable", c, url.Values{"csrf": {h.csrf(c)}}); res.StatusCode != 303 || !h.snap.Config.APIs["jira"].Disabled {
		t.Error("disable")
	}
	if res, _ := h.do("POST", "/apis/jira/delete", c, url.Values{"csrf": {h.csrf(c)}}); res.StatusCode != 303 || h.snap.Config.APIs["jira"].URL != "" {
		t.Error("delete")
	}
	// The key form offers the APIs.
	if page := mustPage(t, h, c, "/keys/new"); !strings.Contains(page, `name="api" value="github"`) {
		t.Error("key form lacks the APIs")
	}
	// The MCP server page shows its discovered connection.
	if page := mustPage(t, h, c, "/mcp/linear"); !strings.Contains(page, "mcp:linear") || !strings.Contains(page, "(discovered)") {
		t.Error("MCP page lacks the OAuth state")
	}
}

func TestConnectionPages(t *testing.T) {
	as := oauthtest.New()
	t.Cleanup(as.Close)
	h := newHarness(t, "")
	path := liveConfig(t, h, "security:\n  ssrf: { allow: [127.0.0.1] }\noauth:\n  connections:\n    app:\n"+
		"      client_id: "+as.ClientID+"\n      client_secret: \""+as.ClientSecret+"\"\n      authorize_url: "+as.URL+"/authorize\n"+
		"      token_url: "+as.URL+"/token\n      revoke_url: "+as.URL+"/revoke\napis:\n  a: { url: https://a.example, oauth: app }\n")
	withOAuth(t, h)
	c := h.signIn("admin", testPassword)
	page := mustPage(t, h, c, "/connections")
	if !strings.Contains(page, "not connected") || !strings.Contains(page, "API a") || !strings.Contains(page, "/oauth/callback") {
		t.Errorf("list:\n%.1500s", page)
	}
	// Connect: off to the provider, back through the callback.
	res, _ := h.do("POST", "/connections/app/connect", c, url.Values{"csrf": {h.csrf(c)}})
	link := res.Header.Get("Location")
	if res.StatusCode != 303 || !strings.HasPrefix(link, as.URL+"/authorize?") {
		t.Fatalf("connect: %d %s", res.StatusCode, link)
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, _ := url.Parse(resp.Header.Get("Location"))
	if res, body := h.do("GET", "/oauth/complete?"+back.RawQuery, c, nil); res.StatusCode != 200 || !strings.Contains(body, "app is connected") {
		t.Fatalf("complete: %d", res.StatusCode)
	}
	if page := mustPage(t, h, c, "/connections"); !strings.Contains(page, ">connected<") || !strings.Contains(page, "/connections/app/disconnect") {
		t.Error("connected state not shown")
	}
	if res, _ := h.do("POST", "/connections/app/refresh", c, url.Values{"csrf": {h.csrf(c)}}); res.Header.Get("Location") != "/connections?done=refreshed" ||
		as.Count("refresh_token") != 1 {
		t.Errorf("refresh: %s", res.Header.Get("Location"))
	}
	if res, _ := h.do("POST", "/connections/app/disconnect", c, url.Values{"csrf": {h.csrf(c)}}); res.Header.Get("Location") != "/connections?done=disconnected" ||
		len(as.Revoked) != 2 {
		t.Errorf("disconnect: %s %v", res.Header.Get("Location"), as.Revoked)
	}
	// A new connection from a preset.
	page = mustPage(t, h, c, "/connections/new?preset=zendesk")
	if !strings.Contains(page, "preset: zendesk") || !strings.Contains(page, "subdomain:") || !strings.Contains(page, "ZENDESK_CLIENT_ID") {
		t.Errorf("preset template:\n%.1500s", page)
	}
	f := url.Values{"csrf": {h.csrf(c)}, "base": {baseRe.FindStringSubmatch(page)[1]}, "name": {"zd"}, "action": {"save"},
		"content": {"preset: zendesk\nclient_id: z\nconfig: { subdomain: acme }\n"}}
	if res, _ := h.do("POST", "/connections/new", c, f); res.StatusCode != 303 || h.snap.Config.OAuth.Connections["zd"].Config["subdomain"] != "acme" {
		t.Fatalf("create: %d", res.StatusCode)
	}
	f.Set("name", "zd2")
	f.Set("base", baseRe.FindStringSubmatch(mustPage(t, h, c, "/connections/new"))[1])
	f.Set("content", "preset: zendesk\nclient_id: z\n")
	if res, body := h.do("POST", "/connections/new", c, f); res.StatusCode != 422 || !strings.Contains(body, "config.subdomain is required") {
		t.Errorf("missing field: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/connections/zd/delete", c, url.Values{"csrf": {h.csrf(c)}}); res.StatusCode != 303 {
		t.Error("delete")
	}
	if got, _ := os.ReadFile(path); strings.Contains(string(got), "zd:") {
		t.Errorf("deleted connection still in the file:\n%s", got)
	}
	if _, err := h.u.opts.OAuth.Token(context.Background(), "app"); err == nil {
		t.Error("disconnected: no token")
	}
}
