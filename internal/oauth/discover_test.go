// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth/oauthtest"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// mcpResource is an MCP server that wants a token from as: 401 with
// resource_metadata, the RFC 9728 document, 200 with a valid token.
func mcpResource(t *testing.T, as *oauthtest.Server, withHeader bool) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/.well-known/oauth-protected-resource/mcp":
			fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q],"scopes_supported":["mcp:all"]}`, srv.URL+"/mcp", as.URL)
		case r.URL.Path != "/mcp":
			http.NotFound(w, r)
		case as.Valid(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")):
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":0,"result":{}}`)
		default:
			if withHeader {
				w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource/mcp", scope="mcp:read mcp:write"`)
			}
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func autoManager(t *testing.T, serverURL string) (*Manager, *store.OAuthStore) {
	cfg := config.Default()
	cfg.Security.SSRF.Allow = []string{"127.0.0.1"}
	cfg.MCP.Servers = map[string]config.MCPServer{"jira": {URL: serverURL, OAuth: config.OAuthAuto}}
	st, err := store.OpenOAuth(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secretbox.Load(t.TempDir(), func(string) string { return "" })
	return New(Options{Config: func() *config.Config { return cfg }, Store: st, Box: box}), st
}

func consent(t *testing.T, m *Manager, name string) error {
	t.Helper()
	link, err := m.Begin(context.Background(), name, "ui:a", redirect)
	if err != nil {
		return err
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(link)
	if err != nil {
		return err
	}
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != http.StatusFound {
		return fmt.Errorf("authorize: %d", resp.StatusCode)
	}
	_, err = m.Complete(context.Background(), Callback{State: back.Query().Get("state"), Code: back.Query().Get("code")}, "ui:a")
	return err
}

func TestDiscovery(t *testing.T) {
	for _, withHeader := range []bool{true, false} { // the 401's pointer, or the well-known URI
		as := oauthtest.New()
		t.Cleanup(as.Close)
		mcp := mcpResource(t, as, withHeader)
		m, st := autoManager(t, mcp.URL+"/mcp")
		ctx := context.Background()
		if _, err := m.Token(ctx, "mcp:jira"); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("before: %v", err)
		}
		if err := consent(t, m, "mcp:jira"); err != nil {
			t.Fatalf("header=%v: %v", withHeader, err)
		}
		q := as.LastAuth
		wantScope := "mcp:read mcp:write"
		if !withHeader {
			wantScope = "mcp:all"
		}
		if !strings.HasPrefix(q.Get("client_id"), "dyn-") || q.Get("resource") != mcp.URL+"/mcp" ||
			q.Get("code_challenge_method") != "S256" || q.Get("scope") != wantScope {
			t.Errorf("authorization request %v", q)
		}
		tok, err := m.Token(ctx, "mcp:jira")
		if err != nil || !as.Valid(tok.Access) {
			t.Fatalf("token: %v", err)
		}
		if err := m.Refresh(ctx, "mcp:jira"); err != nil {
			t.Fatal(err)
		}
		if len(as.Resources) != 2 || as.Resources[1] != mcp.URL+"/mcp" {
			t.Errorf("token requests' resource: %v", as.Resources)
		}
		// A second connect reuses the registered client.
		if err := consent(t, m, "mcp:jira"); err != nil || as.Count("register") != 1 {
			t.Errorf("reconnect: %v, %d registrations", err, as.Count("register"))
		}
		sts, _ := Statuses(ctx, m.o.Config(), st)
		if len(sts) != 1 || sts[0].Name != "mcp:jira" || sts[0].State != StateConnected || sts[0].Orphan {
			t.Errorf("statuses %+v", sts)
		}
	}
}

func TestDiscoveryFailures(t *testing.T) {
	// No metadata anywhere and no /register: a clear error.
	bare := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(bare.Close)
	m, _ := autoManager(t, bare.URL+"/mcp")
	if _, err := m.Begin(context.Background(), "mcp:jira", "ui:a", redirect); err == nil || !strings.Contains(err.Error(), "client registration") {
		t.Errorf("bare server: %v", err)
	}
	if _, err := m.Begin(context.Background(), "mcp:ghost", "ui:a", redirect); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown server: %v", err)
	}
}

func TestAuthParams(t *testing.T) {
	p := authParams(`Bearer realm="x", error="invalid_token", resource_metadata="https://a/b?c=\"d\"", scope=files:read`)
	if p["resource_metadata"] != `https://a/b?c="d"` || p["scope"] != "files:read" || p["error"] != "invalid_token" {
		t.Errorf("params %v", p)
	}
	if got := wellKnown("https://as.example.com/tenant/1", "oauth-authorization-server"); len(got) != 2 ||
		got[0] != "https://as.example.com/.well-known/oauth-authorization-server/tenant/1" {
		t.Errorf("well-known %v", got)
	}
	if got := oidcWellKnown("https://as.example.com/t"); len(got) != 3 || got[2] != "https://as.example.com/t/.well-known/openid-configuration" {
		t.Errorf("oidc %v", got)
	}
	if canonical("HTTPS://MCP.Example.com/") != "https://mcp.example.com" || canonical("https://a/mcp#x") != "https://a/mcp" {
		t.Error("canonical")
	}
}
