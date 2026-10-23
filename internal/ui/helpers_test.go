// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/password"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
)

const testPassword = "correct horse battery"

// harness is a UI with its own database and a settable clock.
type harness struct {
	t       *testing.T
	u       *UI
	acc     *store.Accounts
	trail   *audit.Log
	db      string
	snap    *snapshot.Snapshot
	now     time.Time
	changed []string // users whose password changed
}

func newHarness(t *testing.T, mount string) *harness {
	t.Helper()
	db := filepath.Join(t.TempDir(), "pg.db")
	acc, err := store.OpenAccounts(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { acc.Close() })
	r, err := store.OpenReader(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	box, err := secretbox.Load(t.TempDir(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	trail, err := audit.Open(db, audit.Options{Box: func() (*secretbox.Box, error) { return box, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { trail.Close() })
	h := &harness{t: t, acc: acc, trail: trail, db: db, now: time.Now()}
	h.setConfig(config.Default())
	h.u, err = New(Options{Mount: mount, Accounts: acc, Audit: trail, Requests: r, GatewayURL: "http://127.0.0.1:7878",
		Snapshot: func() *snapshot.Snapshot { return h.snap }, Started: h.now.Add(-90 * time.Minute),
		Now:             func() time.Time { return h.now },
		PasswordChanged: func(u string) { h.changed = append(h.changed, u) }})
	if err != nil {
		t.Fatal(err)
	}
	h.addUser("admin", false)
	return h
}

// audited returns the newest n audit entries.
func (h *harness) audited(n int) []store.AuditRow {
	h.t.Helper()
	rows, err := h.trail.Page(context.Background(), store.AuditFilter{}, n)
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

// setConfig swaps the live config, as a reload would.
func (h *harness) setConfig(cfg *config.Config) {
	h.t.Helper()
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		h.t.Fatal(err)
	}
	h.snap = snap
}

func (h *harness) addUser(name string, mustChange bool) {
	h.t.Helper()
	hash, _ := password.HashWith(testPassword, 1000)
	if err := h.acc.AddUser(context.Background(), name, hash, mustChange); err != nil {
		h.t.Fatal(err)
	}
}

// do sends a request; form, when set, is posted url-encoded.
func (h *harness) do(method, path string, c *http.Cookie, form url.Values, hdr ...string) (*http.Response, string) {
	h.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.u.ServeHTTP(rec, req)
	res := rec.Result()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

// signIn returns the session cookie of a successful sign-in.
func (h *harness) signIn(name, pw string) *http.Cookie {
	h.t.Helper()
	res, body := h.do("POST", h.u.opts.Mount+"/login", nil, url.Values{"name": {name}, "password": {pw}})
	if res.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("sign-in %s: %d %s", name, res.StatusCode, body)
	}
	return sessionCookie(h.t, res)
}

func sessionCookie(t *testing.T, res *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range res.Cookies() {
		if c.Name == cookieName && c.MaxAge > 0 {
			return c
		}
	}
	t.Fatalf("no session cookie in %v", res.Header["Set-Cookie"])
	return nil
}

var csrfRe = regexp.MustCompile(`name="csrf-token" content="([^"]+)"`)

// csrf reads the token from a signed-in page.
func (h *harness) csrf(c *http.Cookie) string {
	h.t.Helper()
	_, body := h.do("GET", h.u.opts.Mount+"/", c, nil)
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		h.t.Fatalf("no csrf token in page")
	}
	return m[1]
}
