// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth"
)

// fakeTokens hands out t1 until a 401 rejects it, then t2.
type fakeTokens struct {
	mu          sync.Mutex
	current     string
	invalidated []string
	err         error
}

func (f *fakeTokens) Token(context.Context, string) (oauth.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return oauth.Token{Access: f.current, Type: "Bearer"}, f.err
}

func (f *fakeTokens) Invalidate(_ string, t oauth.Token) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invalidated = append(f.invalidated, t.Access)
	if t.Access == f.current {
		f.current = "t2"
	}
}

func oauthHarness(t *testing.T, tokens Tokens) *harness {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.OAuth = "gh"
		c.APIs["echo"] = a
		c.OAuth.Connections = map[string]config.OAuthConnection{"gh": {Preset: "github", ClientID: "x"}}
	})
	h.gw.opts.Tokens = tokens
	return h
}

func TestOAuthToken(t *testing.T) {
	tokens := &fakeTokens{current: "t1"}
	h := oauthHarness(t, tokens)
	valid := "Bearer t1"
	h.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != valid {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, "ok")
	})
	r := h.do("POST", "/api/echo/x", h.full, `{"a":1}`, "Content-Type", "application/json")
	if r.status != 200 || h.received()[0].header.Get("Authorization") != "Bearer t1" {
		t.Fatalf("first: %d %v", r.status, h.received())
	}
	// The provider revoked t1: renewed once, the body sent again.
	h.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t2" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, "ok")
	})
	r = h.do("POST", "/api/echo/x", h.full, `{"a":2}`, "Content-Type", "application/json")
	got := h.received()
	if r.status != 200 || len(got) != 3 || got[2].body != `{"a":2}` || len(tokens.invalidated) != 1 {
		t.Fatalf("after revocation: %d, %d requests, invalidated %v", r.status, len(got), tokens.invalidated)
	}
	// A 401 the new token can't fix goes back to the caller as it is.
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	if r := h.do("GET", "/api/echo/x", h.full, ""); r.status != 401 {
		t.Errorf("persistent 401: %d", r.status)
	}
}

func TestOAuthUnavailable(t *testing.T) {
	h := oauthHarness(t, &fakeTokens{err: fmt.Errorf("OAuth connection %q is %w", "gh", oauth.ErrNotConnected)})
	r := h.do("GET", "/api/echo/x", h.full, "")
	if r.status != 502 || r.errType() != errOAuth || !strings.Contains(r.body, "promptgate oauth connect gh") || len(h.received()) != 0 {
		t.Errorf("not connected: %d %s", r.status, r.body)
	}
	if e := h.waitLogged(1)[0]; e.Err == nil || !strings.Contains(e.Err.Error(), "not connected") {
		t.Errorf("logged %+v", e)
	}
	none := oauthHarness(t, nil)
	if r := none.do("GET", "/api/echo/x", none.full, ""); r.status != 502 || !strings.Contains(r.body, "logging.store") {
		t.Errorf("no store: %d %s", r.status, r.body)
	}
}
