// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/oauth/oauthtest"
)

func freePort(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func TestOAuthCommands(t *testing.T) {
	as := oauthtest.New()
	t.Cleanup(as.Close)
	as.RequirePKCE = true
	h := newHarness(t, nil)
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	cb := "http://" + freePort(t) + "/cb"
	conn := "      client_id: " + as.ClientID + "\n      client_secret: \"" + as.ClientSecret + "\"\n" +
		"      token_url: " + as.URL + "/token\n      revoke_url: " + as.URL + "/revoke\n"
	body := "security:\n  ssrf: { allow: [127.0.0.1] }\noauth:\n  redirect_url: " + cb + "\n  connections:\n" +
		"    app:\n      authorize_url: " + as.URL + "/authorize\n" + conn +
		"    svc:\n      grant: client_credentials\n" + conn
	if err := os.WriteFile(h.configPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// The "browser" follows the provider's redirect to the command's listener.
	old := openURL
	openURL = func(u string) error {
		go func() {
			if resp, err := http.Get(u); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	t.Cleanup(func() { openURL = old })

	if code := h.run("oauth", "list"); code != 0 || !strings.Contains(h.out.String(), "not connected") || !strings.Contains(h.out.String(), "client credentials") {
		t.Fatalf("list before:\n%s %s", h.out, h.err)
	}
	if code := h.run("oauth", "connect", "app", "--timeout", "10s"); code != 0 || !strings.Contains(h.out.String(), "app connected") {
		t.Fatalf("connect:\n%s %s", h.out, h.err)
	}
	if code := h.run("oauth", "connect", "svc"); code != 0 || as.Count("client_credentials") != 1 {
		t.Fatalf("connect svc:\n%s %s", h.out, h.err)
	}
	if code := h.run("oauth", "refresh", "app"); code != 0 || as.Count("refresh_token") != 1 || !strings.Contains(h.out.String(), "renewed") {
		t.Errorf("refresh:\n%s %s", h.out, h.err)
	}
	h.run("oauth", "list")
	if strings.Count(h.out.String(), "connected") != 2 || strings.Contains(h.out.String(), "not connected") {
		t.Errorf("list after:\n%s", h.out)
	}
	// Secrets never show.
	h.run("oauth", "list", "--json")
	if strings.Contains(h.out.String(), as.ClientSecret) || strings.Contains(h.out.String(), "access") {
		t.Errorf("json leaks:\n%s", h.out)
	}
	if code := h.run("oauth", "disconnect", "app"); code != 0 || len(as.Revoked) != 2 {
		t.Errorf("disconnect: %s %s %v", h.out, h.err, as.Revoked)
	}
	// svc leaves the config: prune deletes its token.
	if err := os.WriteFile(h.configPath(), []byte(strings.Split(body, "    svc:")[0]), 0o600); err != nil {
		t.Fatal(err)
	}
	h.run("oauth", "list")
	if !strings.Contains(h.out.String(), "oauth prune") {
		t.Errorf("orphan not shown:\n%s", h.out)
	}
	if code := h.run("oauth", "prune"); code != 0 || !strings.Contains(h.out.String(), "1 token(s) deleted") {
		t.Errorf("prune:\n%s %s", h.out, h.err)
	}
	if code := h.run("oauth", "connect", "ghost"); code != 1 {
		t.Error("unknown connection must fail")
	}
}
