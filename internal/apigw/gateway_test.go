// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestForward(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.Headers.Set = map[string]string{"Authorization": "Bearer upstream-secret", "X-Caller": "{{ key }}|{{ user }}|{{ request_id }}"}
		c.APIs["echo"] = a
	})
	r := h.do("POST", "/api/echo/repos/acme%2Fapp/issues?state=open&x=1", h.full, `{"a":1}`,
		"Content-Type", "application/json", "X-Api-Key", "pg_leak", "Cookie", "c=1", "X-PromptGate-User", "alice",
		"X-Forwarded-For", "6.6.6.6", "X-Custom", "kept", "Connection", "X-Hop", "X-Hop", "dropped")
	if r.status != 200 || r.body != "ok" || r.header.Get("Set-Cookie") != "" || r.header.Get("X-Upstream") != "yes" {
		t.Fatalf("reply = %+v", r)
	}
	id := r.header.Get(HeaderRequestID)
	got := h.received()[0]
	if got.method != "POST" || got.uri != "/base/repos/acme%2Fapp/issues?state=open&x=1" || got.body != `{"a":1}` {
		t.Errorf("upstream saw %+v", got)
	}
	want := map[string]string{"Authorization": "Bearer upstream-secret", "X-Caller": "full|alice|" + id,
		"Content-Type": "application/json", "X-Custom": "kept", "X-Api-Key": "", "Cookie": "", "X-Promptgate-User": "",
		"X-Forwarded-For": "", "X-Hop": "", "User-Agent": "Go-http-client/1.1"}
	for k, v := range want {
		if got.header.Get(k) != v {
			t.Errorf("upstream header %s = %q, want %q", k, got.header.Get(k), v)
		}
	}
	if !strings.HasPrefix(id, "req_") {
		t.Errorf("request id %q", id)
	}
}

func TestRefusals(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["other"]
		a.Methods = []string{"GET", "HEAD"}
		c.APIs["other"] = a
		c.APIs["off"] = config.API{URL: "https://example.com", Disabled: true}
	})
	for _, tc := range []struct {
		method, path, key string
		status            int
		typ               string
	}{
		{"GET", "/api/echo/x", "", 401, errUnauthorized},
		{"GET", "/api/echo/x", "pg_wrong", 401, errUnauthorized},
		{"GET", "/api/echo/x", h.other, 403, errForbidden},
		{"GET", "/api/nope/x", h.full, 404, errNotFound},
		{"GET", "/api/off/x", h.full, 404, errNotFound},
		{"POST", "/api/other/x", h.full, 405, errMethod},
		{"GET", "/api/echo/a/%2e%2e/b", h.full, 400, errBadRequest},
		{"GET", "/api/echo/a/.%2E/b", h.full, 400, errBadRequest},
		{"GET", "/api/echo/..%2fadmin", h.full, 400, errBadRequest},
		{"GET", "/api/echo/a%5c..%5cadmin", h.full, 400, errBadRequest},
		{"GET", "/api/echo/%2e", h.full, 400, errBadRequest},
		{"GET", "/api/echo/..;x=1/admin", h.full, 400, errBadRequest},
		{"GET", "/api/echo/a/..%3B/admin", h.full, 400, errBadRequest},
		{"GET", "/api/echo/a%00b", h.full, 400, errBadRequest},
	} {
		r := h.do(tc.method, tc.path, tc.key, "")
		if r.status != tc.status || r.errType() != tc.typ {
			t.Errorf("%s %s: %d %s, want %d %s", tc.method, tc.path, r.status, r.body, tc.status, tc.typ)
		}
	}
	if r := h.do("POST", "/api/other/x", h.full, ""); r.header.Get("Allow") != "GET, HEAD" {
		t.Errorf("Allow = %q", r.header.Get("Allow"))
	}
	if r := h.do("GET", "/api/echo/x", "", ""); r.header.Get("WWW-Authenticate") == "" {
		t.Error("401 without WWW-Authenticate")
	}
	if n := len(h.received()); n != 0 {
		t.Errorf("%d refused requests reached the API", n)
	}
	// The caller's own .. is cleaned by the mux before it gets here; a
	// path that stays inside the API is fine.
	if r := h.do("GET", "/api/echo/a/b..c/%2e%2ex", h.full, ""); r.status != 200 {
		t.Errorf("dots inside names: %d %s", r.status, r.body)
	}
}

func TestPathAndQuery(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["other"]
		a.Query = config.APIQueryDrop
		c.APIs["other"] = a
	})
	for path, want := range map[string]string{
		"/api/echo":          "/base",
		"/api/echo/":         "/base/",
		"/api/echo/v1/x?q=1": "/base/v1/x?q=1",
		"/api/other/v1?q=1":  "/v1",
	} {
		h.mu.Lock()
		h.got = nil
		h.mu.Unlock()
		r := h.do("GET", path, h.full, "")
		if r.status != 200 || len(h.received()) != 1 || h.received()[0].uri != want {
			t.Errorf("%s → %v, want %s (%d)", path, h.received(), want, r.status)
		}
	}
}

func TestHeaderPolicy(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.Headers.Forward = []string{"accept", "x-keep", "x-blocked"}
		a.Headers.Block = []string{"X-Blocked"}
		a.Forwarded = true
		c.APIs["echo"] = a
	})
	h.do("POST", "/api/echo/x", h.full, "{}", "Accept", "a/b", "X-Keep", "1", "X-Blocked", "1", "X-Other", "1",
		"Content-Type", "application/json", "User-Agent", "agent/1")
	got := h.received()[0].header
	for k, v := range map[string]string{"Accept": "a/b", "X-Keep": "1", "X-Blocked": "", "X-Other": "",
		"Content-Type": "application/json", "User-Agent": "", "X-Forwarded-For": "127.0.0.1", "X-Forwarded-Proto": "http"} {
		if got.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, got.Get(k), v)
		}
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	h := newHarness(t)
	h.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	})
	r := h.do("GET", "/api/echo/x", h.full, "")
	if r.status != 302 || r.header.Get("Location") != "http://169.254.169.254/latest/meta-data/" || len(h.received()) != 1 {
		t.Errorf("reply = %d %v", r.status, r.header)
	}
}
