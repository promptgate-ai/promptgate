// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/password"
)

func TestSignedOutSeesOnlyTheSignIn(t *testing.T) {
	h := newHarness(t, "")
	for _, p := range []string{"/", "/nope", "/account/password"} {
		res, _ := h.do("GET", p+"?a=1", nil, nil)
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login?next="+url.QueryEscape(p+"?a=1") {
			t.Errorf("GET %s: %d %s", p, res.StatusCode, res.Header.Get("Location"))
		}
	}
	if res, _ := h.do("POST", "/logout", nil, url.Values{}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST without session: %d", res.StatusCode)
	}
	res, body := h.do("GET", "/login", nil, nil)
	if res.StatusCode != 200 || !strings.Contains(body, `name="password"`) || strings.Contains(body, `class="sidebar"`) {
		t.Errorf("sign-in page: %d", res.StatusCode)
	}
	// A forged session is no session.
	if res, _ := h.do("GET", "/", &http.Cookie{Name: cookieName, Value: strings.Repeat("a", 43)}, nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("forged cookie: %d", res.StatusCode)
	}
}

func TestSignInAndOut(t *testing.T) {
	h := newHarness(t, "")
	for _, c := range []struct{ name, pw string }{{"admin", "wrong password!"}, {"nobody", testPassword}, {"", ""}} {
		res, body := h.do("POST", "/login", nil, url.Values{"name": {c.name}, "password": {c.pw}})
		if res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Wrong name or password.") || len(res.Cookies()) != 0 {
			t.Errorf("%q: %d", c.name, res.StatusCode)
		}
	}
	res, _ := h.do("POST", "/login", nil, url.Values{"name": {"admin"}, "password": {testPassword}, "next": {"/nope?x=1"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/nope?x=1" {
		t.Fatalf("sign-in: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	c := sessionCookie(t, res)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Secure || len(c.Value) != 43 {
		t.Errorf("cookie %+v", c)
	}
	if res, _ := h.do("GET", "/login", c, nil); res.StatusCode != http.StatusSeeOther {
		t.Error("signed in, /login goes home")
	}
	if u, _ := h.acc.GetUser(context.Background(), "admin"); u.LastLogin.IsZero() {
		t.Error("last login not recorded")
	}

	// Signing out needs the CSRF token.
	if res, _ := h.do("POST", "/logout", c, url.Values{}); res.StatusCode != http.StatusForbidden {
		t.Errorf("logout without token: %d", res.StatusCode)
	}
	res, _ = h.do("POST", "/logout", c, url.Values{"csrf": {h.csrf(c)}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Fatalf("logout: %d", res.StatusCode)
	}
	if res, _ := h.do("GET", "/", c, nil); res.StatusCode != http.StatusSeeOther {
		t.Error("the old cookie must not work after sign-out")
	}
	log := h.audited(10)
	var actions []string
	for _, e := range log {
		actions = append(actions, e.Action)
	}
	if strings.Join(actions, ",") != "auth.logout,auth.login,auth.login_failed,auth.login_failed,auth.login_failed" ||
		log[0].IP != "192.0.2.1" || log[0].Actor != "ui:admin" {
		t.Errorf("audit %v %+v", actions, log[0])
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{"/logs?x=1": "/logs?x=1", "//evil.com": "/", "/\\evil.com": "/",
		"https://evil.com": "/", "": "/", "logs": "/", "/a\r\nb": "/"} {
		if got := safeNext(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestCrossSitePostsAreRefused(t *testing.T) {
	h := newHarness(t, "")
	form := url.Values{"name": {"admin"}, "password": {testPassword}}
	if res, _ := h.do("POST", "/login", nil, form, "Sec-Fetch-Site", "cross-site"); res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site sign-in: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/login", nil, form, "Origin", "https://evil.example"); res.StatusCode != http.StatusForbidden {
		t.Errorf("foreign origin: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/login", nil, form, "Sec-Fetch-Site", "same-origin"); res.StatusCode != http.StatusSeeOther {
		t.Errorf("same-origin: %d", res.StatusCode)
	}
}

func TestSignInThrottle(t *testing.T) {
	h := newHarness(t, "")
	wrong := url.Values{"name": {"admin"}, "password": {"nope nope nope"}}
	for range failsPerUser {
		h.do("POST", "/login", nil, wrong)
	}
	res, body := h.do("POST", "/login", nil, url.Values{"name": {"Admin"}, "password": {testPassword}})
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" || !strings.Contains(body, "this user") {
		t.Fatalf("locked user: %d %s", res.StatusCode, res.Header.Get("Retry-After"))
	}
	h.now = h.now.Add(failWindow + time.Second)
	h.signIn("admin", testPassword)

	// Per address, across names (known ones: unknown names cost a
	// full-strength hash each).
	for i := range failsPerIP {
		name := "u" + string(rune('a'+i))
		h.addUser(name, false)
		h.do("POST", "/login", nil, url.Values{"name": {name}, "password": {"x"}})
	}
	if res, body := h.do("POST", "/login", nil, url.Values{"name": {"admin"}, "password": {testPassword}}); res.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "this address") {
		t.Errorf("locked address: %d", res.StatusCode)
	}
}

func TestPasswordChange(t *testing.T) {
	h := newHarness(t, "")
	h.addUser("first", true)
	c := h.signIn("first", testPassword)
	other := h.signIn("first", testPassword) // another browser
	if res, _ := h.do("GET", "/", c, nil); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/account/password" {
		t.Fatalf("must change first: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	res, body := h.do("GET", "/account/password", c, nil)
	if res.StatusCode != 200 || !strings.Contains(body, "Choose your own password") {
		t.Fatalf("page: %d", res.StatusCode)
	}
	tok := csrfRe.FindStringSubmatch(body)[1]
	post := func(cur, nw, conf string) (*http.Response, string) {
		return h.do("POST", "/account/password", c, url.Values{"csrf": {tok}, "current": {cur}, "new": {nw}, "confirm": {conf}})
	}
	for _, f := range []struct{ cur, nw, conf, want string }{
		{"bad", "a new long password", "a new long password", "current password is wrong"},
		{testPassword, "short", "short", "at least 12 characters"},
		{testPassword, testPassword, testPassword, "different from the current"},
		{testPassword, "a new long password", "another long one", "match"},
	} {
		if res, body := post(f.cur, f.nw, f.conf); res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, f.want) {
			t.Errorf("%q: %d", f.want, res.StatusCode)
		}
	}
	res, _ = post(testPassword, "a new long password", "a new long password")
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/?done=password" {
		t.Fatalf("change: %d", res.StatusCode)
	}
	fresh := sessionCookie(t, res)
	if res, body := h.do("GET", "/?done=password", fresh, nil); res.StatusCode != 200 || !strings.Contains(body, `data-flash="success"`) {
		t.Errorf("after change: %d", res.StatusCode)
	}
	for _, old := range []*http.Cookie{c, other} {
		if res, _ := h.do("GET", "/", old, nil); res.StatusCode != http.StatusSeeOther {
			t.Error("old sessions end with the password change")
		}
	}
	if u, _ := h.acc.GetUser(context.Background(), "first"); u.MustChange {
		t.Error("must_change not cleared")
	}
	if len(h.changed) != 1 || h.changed[0] != "first" {
		t.Errorf("hook: %v", h.changed)
	}
	h.signIn("first", "a new long password")
}

func TestSessionsExpire(t *testing.T) {
	h := newHarness(t, "")
	c := h.signIn("admin", testPassword)
	h.now = h.now.Add(11 * time.Hour)
	if res, _ := h.do("GET", "/", c, nil); res.StatusCode != 200 {
		t.Fatal("still within the idle limit")
	}
	h.now = h.now.Add(13 * time.Hour)
	if res, _ := h.do("GET", "/", c, nil); res.StatusCode != http.StatusSeeOther {
		t.Error("idle session must expire")
	}
	c = h.signIn("admin", testPassword)
	for range 16 { // active every 11 hours, but a week at most
		h.now = h.now.Add(11 * time.Hour)
		h.do("GET", "/", c, nil)
	}
	if res, _ := h.do("GET", "/", c, nil); res.StatusCode != http.StatusSeeOther {
		t.Error("sessions end after seven days")
	}
}

func TestMountedAuth(t *testing.T) {
	h := newHarness(t, "/ui")
	if res, _ := h.do("GET", "/ui/", nil, nil); res.Header.Get("Location") != "/ui/login?next=%2F" {
		t.Errorf("redirect %s", res.Header.Get("Location"))
	}
	c := h.signIn("admin", testPassword)
	if c.Path != "/ui/" {
		t.Errorf("cookie path %s", c.Path)
	}
	if res, _ := h.do("GET", "/ui/", c, nil); res.StatusCode != 200 {
		t.Errorf("mounted home: %d", res.StatusCode)
	}
}

func TestEnsureAdmin(t *testing.T) {
	h := newHarness(t, "")
	_ = h.acc.RemoveUser(context.Background(), "admin")
	pw, err := EnsureAdmin(context.Background(), h.acc, h.trail)
	if err != nil || len(pw) != 20 {
		t.Fatalf("%q %v", pw, err)
	}
	u, _ := h.acc.GetUser(context.Background(), "admin")
	if ok, _ := password.Verify(u.Hash, pw); !ok || !u.MustChange {
		t.Errorf("admin %+v", u)
	}
	if again, err := EnsureAdmin(context.Background(), h.acc, h.trail); again != "" || err != nil {
		t.Errorf("second start: %q %v", again, err)
	}
}
