// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth/oauthtest"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

const redirect = "http://127.0.0.1:7879/oauth/callback"

type env struct {
	m   *Manager
	as  *oauthtest.Server
	st  *store.OAuthStore
	box *secretbox.Box
	cfg *config.Config
	now time.Time
	mu  sync.Mutex
}

func (e *env) clock() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }
func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

// newEnv starts a test provider and a manager with connection "app"
// (authorization code) and "svc" (client credentials) at it.
func newEnv(t *testing.T, mutate ...func(*oauthtest.Server, *config.OAuthConnection)) *env {
	t.Helper()
	as := oauthtest.New()
	t.Cleanup(as.Close)
	app := config.OAuthConnection{ClientID: as.ClientID, ClientSecret: as.ClientSecret,
		AuthorizeURL: as.URL + "/authorize", TokenURL: as.URL + "/token", RevokeURL: as.URL + "/revoke", Scopes: []string{"read", "write"}}
	for _, m := range mutate {
		m(as, &app)
	}
	svc := app
	svc.Grant = config.GrantClientCredentials
	cfg := config.Default()
	cfg.OAuth.Connections = map[string]config.OAuthConnection{"app": app, "svc": svc}
	cfg.Security.SSRF.Allow = []string{"127.0.0.1"}
	st, err := store.OpenOAuth(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secretbox.Load(t.TempDir(), func(string) string { return "" })
	e := &env{as: as, st: st, box: box, cfg: cfg, now: time.Now()}
	e.m = New(Options{Config: func() *config.Config { return cfg }, Store: st, Box: box, Now: e.clock})
	return e
}

// connect runs the browser part: open the authorize URL, follow the
// provider's redirect no further, hand the callback to Complete.
func (e *env) connect(t *testing.T, owner, completer string) (string, error) {
	t.Helper()
	u, err := e.m.Begin(context.Background(), "app", owner, redirect)
	if err != nil {
		t.Fatal(err)
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: %d %v", resp.StatusCode, err)
	}
	q := back.Query()
	return e.m.Complete(context.Background(), Callback{State: q.Get("state"), Code: q.Get("code"), Error: q.Get("error")}, completer)
}

func TestAuthorizationCode(t *testing.T) {
	for _, basic := range []bool{false, true} {
		e := newEnv(t, func(as *oauthtest.Server, c *config.OAuthConnection) {
			as.Basic, as.RequirePKCE = basic, true
			if basic {
				c.TokenAuth = "basic"
			}
		})
		ctx := context.Background()
		if _, err := e.m.Token(ctx, "app"); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("before consent: %v", err)
		}
		if name, err := e.connect(t, "ui:alice", "ui:alice"); err != nil || name != "app" {
			t.Fatalf("basic=%v: connect: %s %v", basic, name, err)
		}
		if q := e.as.LastAuth; q.Get("scope") != "read write" || q.Get("code_challenge_method") != "S256" || len(q.Get("state")) < 40 {
			t.Errorf("authorization request %v", q)
		}
		tok, err := e.m.Token(ctx, "app")
		if err != nil || !e.as.Valid(tok.Access) || tok.Header() != "Bearer "+tok.Access {
			t.Fatalf("token: %+v %v", tok, err)
		}
		// Within its lifetime the stored token is reused.
		again, _ := e.m.Token(ctx, "app")
		if again != tok || e.as.Count("refresh_token") != 0 {
			t.Error("a valid token was renewed")
		}
	}
}

func TestStateIsBoundAndSingleUse(t *testing.T) {
	e := newEnv(t)
	if _, err := e.connect(t, "ui:alice", "ui:mallory"); !errors.Is(err, ErrOwner) {
		t.Errorf("another session: %v", err)
	}
	// A CLI authorization may be completed in any signed-in UI session.
	if _, err := e.connect(t, OwnerCLI, "ui:bob"); err != nil {
		t.Errorf("cli: %v", err)
	}
	if _, err := e.m.Complete(context.Background(), Callback{State: "forged", Code: "x"}, "ui:alice"); !errors.Is(err, store.ErrNoPending) {
		t.Errorf("forged state: %v", err)
	}
	u, _ := e.m.Begin(context.Background(), "app", "ui:a", redirect)
	state := mustQuery(t, u).Get("state")
	_, _ = e.m.Complete(context.Background(), Callback{State: state, Error: "access_denied"}, "ui:a")
	if _, err := e.m.Complete(context.Background(), Callback{State: state, Code: "x"}, "ui:a"); !errors.Is(err, store.ErrNoPending) {
		t.Errorf("state used twice: %v", err)
	}
	if _, err := e.m.Begin(context.Background(), "svc", "ui:a", redirect); err == nil {
		t.Error("client credentials need no consent")
	}
}

func TestRefresh(t *testing.T) {
	e := newEnv(t, func(as *oauthtest.Server, _ *config.OAuthConnection) { as.Rotate = true })
	ctx := context.Background()
	if _, err := e.connect(t, "ui:a", "ui:a"); err != nil {
		t.Fatal(err)
	}
	first, _ := e.m.Token(ctx, "app")
	e.advance(59*time.Minute + 30*time.Second) // inside the minute before expiry
	var wg sync.WaitGroup
	got := make([]Token, 10)
	for i := range got {
		wg.Go(func() { got[i], _ = e.m.Token(ctx, "app") })
	}
	wg.Wait()
	if e.as.Count("refresh_token") != 1 {
		t.Errorf("%d refreshes for 10 concurrent requests, want 1", e.as.Count("refresh_token"))
	}
	for _, g := range got {
		if g.Access == first.Access || !e.as.Valid(g.Access) || g != got[0] {
			t.Fatalf("refreshed tokens %+v", got)
		}
	}
	// A 401 renews at once, but only the rejected token.
	e.m.Invalidate("app", first)
	if t2, _ := e.m.Token(ctx, "app"); t2 != got[0] {
		t.Error("an old token's 401 renewed the current one")
	}
	e.m.Invalidate("app", got[0])
	if t3, err := e.m.Token(ctx, "app"); err != nil || t3 == got[0] || e.as.Count("refresh_token") != 2 {
		t.Errorf("after 401: %+v %v", t3, err)
	}
	// The provider voids the refresh token: a person must reconnect.
	e2 := newEnv(t)
	_, _ = e2.connect(t, "ui:a", "ui:a")
	e2.as.Expire()
	_ = e2.st.SaveToken(ctx, tokenWithBadRefresh(t, e2))
	e2.advance(2 * time.Hour)
	bus := ops.New()
	sub := bus.Subscribe("test", 4, nil)
	e2.m.o.Events = bus
	for range 2 { // the second call finds the mark: one event
		if _, err := e2.m.Token(ctx, "app"); !errors.Is(err, ErrNeedsReconnect) {
			t.Fatalf("voided refresh token: %v", err)
		}
	}
	if ev := <-sub.Events(); ev.Type != ops.OAuthReconnect || ev.Data["connection"] != "app" || ev.Data["reason"] == "" ||
		len(sub.Events()) != 0 {
		t.Errorf("event %+v", ev)
	}
	if st, _ := Statuses(ctx, e2.m.o.Config(), e2.st); st[0].State != StateNeedsReconnect || st[0].Error == "" {
		t.Errorf("status %+v", st[0])
	}
}

// tokenWithBadRefresh replaces the stored refresh token with one the
// provider never issued.
func tokenWithBadRefresh(t *testing.T, e *env) store.OAuthToken {
	row, err := e.st.Token(context.Background(), "app")
	if err != nil {
		t.Fatal(err)
	}
	box, _ := e.m.box()
	row.Refresh = box.Seal([]byte("voided"), sealContext("app", "refresh"))
	return row
}

func TestClientCredentials(t *testing.T) {
	e := newEnv(t, func(as *oauthtest.Server, _ *config.OAuthConnection) { as.TTL = 0 })
	ctx := context.Background()
	tok, err := e.m.Token(ctx, "svc")
	if err != nil || !e.as.Valid(tok.Access) {
		t.Fatalf("token: %v", err)
	}
	if again, _ := e.m.Token(ctx, "svc"); again != tok || e.as.Count("client_credentials") != 1 {
		t.Error("a token without expiry is kept until a 401")
	}
	e.m.Invalidate("svc", tok)
	if renewed, _ := e.m.Token(ctx, "svc"); renewed == tok || e.as.Count("client_credentials") != 2 {
		t.Error("401 fetches a new client credentials token")
	}
}

func TestDisconnectRevokes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, _ = e.connect(t, "ui:a", "ui:a")
	tok, _ := e.m.Token(ctx, "app")
	if err := e.m.Disconnect(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if e.as.Valid(tok.Access) || len(e.as.Revoked) != 2 {
		t.Errorf("revoked %v", e.as.Revoked)
	}
	if _, err := e.m.Token(ctx, "app"); !errors.Is(err, ErrNotConnected) {
		t.Errorf("after disconnect: %v", err)
	}
	if err := e.m.Disconnect(ctx, "app"); err != nil {
		t.Errorf("twice: %v", err)
	}
}

func TestTokenEndpointSSRF(t *testing.T) {
	e := newEnv(t)
	e.m.o.Config().Security.SSRF.Allow = nil // the test provider is on loopback
	e.m.clients = map[string]*http.Client{}
	if _, err := e.m.Token(context.Background(), "svc"); err == nil {
		t.Error("a loopback token endpoint must be refused without an allowlist entry")
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}
