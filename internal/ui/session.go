// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

const (
	cookieName = "pg_session"
	// maxSessionAge ends every session after a week, however active.
	maxSessionAge = 7 * 24 * time.Hour
	// touchEvery limits writes: activity is recorded once a minute.
	touchEvery = time.Minute
)

// session is the signed-in user of a request.
type session struct {
	user       string
	token      string
	hash       []byte
	csrf       string
	mustChange bool
}

// newToken returns a random session token and its stored hash.
func newToken() (string, []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	return tok, tokenHash(tok)
}

func tokenHash(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

// csrfFor derives a session's CSRF token: forms and scripts echo it, a
// cross-site page can't read it.
func csrfFor(tok string) string {
	h := sha256.Sum256([]byte("pg-csrf\x00" + tok))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// current returns the request's session, or nil when it has none or it
// expired.
func (u *UI) current(r *http.Request) *session {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) != 43 {
		return nil
	}
	h := tokenHash(c.Value)
	ctx := r.Context()
	s, err := u.opts.Accounts.GetSession(ctx, h)
	if err != nil {
		if !errors.Is(err, store.ErrNoSession) {
			u.opts.Log.Error("ui: session lookup failed", "err", err)
		}
		return nil
	}
	now := u.now()
	if now.Sub(s.Seen) > u.opts.SessionTTL || now.Sub(s.Created) > maxSessionAge {
		_ = u.opts.Accounts.DeleteSession(ctx, h)
		return nil
	}
	usr, err := u.opts.Accounts.GetUser(ctx, s.User)
	if err != nil {
		return nil
	}
	if now.Sub(s.Seen) > touchEvery {
		_ = u.opts.Accounts.TouchSession(ctx, h, now)
	}
	return &session{user: usr.Name, token: c.Value, hash: h, csrf: csrfFor(c.Value), mustChange: usr.MustChange}
}

// authed lets only signed-in users through. Unsafe methods also need
// the session's CSRF token. A user who must change their password sees
// nothing else until they have.
func (u *UI) authed(h func(http.ResponseWriter, *http.Request, *session)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := u.current(r)
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead
		if s == nil {
			if !safe {
				http.Error(w, "sign in first", http.StatusUnauthorized)
				return
			}
			next := r.URL.Path
			if r.URL.RawQuery != "" {
				next += "?" + r.URL.RawQuery
			}
			u.redirect(w, r, "/login?next="+url.QueryEscape(next))
			return
		}
		if !safe && !validCSRF(r, s.csrf) {
			http.Error(w, "invalid or missing CSRF token — reload the page", http.StatusForbidden)
			return
		}
		if s.mustChange && r.URL.Path != "/account/password" && r.URL.Path != "/logout" {
			if !safe {
				http.Error(w, "change your password first", http.StatusForbidden)
				return
			}
			u.redirect(w, r, "/account/password")
			return
		}
		h(w, r, s)
	})
}

func validCSRF(r *http.Request, want string) bool {
	got := r.Header.Get("X-CSRF-Token")
	if got == "" {
		got = r.PostFormValue("csrf")
	}
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// startSession signs user in on this browser.
func (u *UI) startSession(w http.ResponseWriter, r *http.Request, user string) error {
	tok, h := newToken()
	if err := u.opts.Accounts.CreateSession(r.Context(), h, user, u.now()); err != nil {
		return err
	}
	http.SetCookie(w, u.cookie(tok, int(maxSessionAge/time.Second)))
	return nil
}

func (u *UI) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: value, Path: u.opts.Mount + "/", MaxAge: maxAge,
		HttpOnly: true, Secure: u.opts.SecureCookies, SameSite: http.SameSiteStrictMode,
	}
}

// redirect sends the browser to a UI path (below the mount).
func (u *UI) redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, u.opts.Mount+path, http.StatusSeeOther)
}

// safeNext keeps a post-login target on this UI: a path, never another
// host ("//evil", "/\evil") or scheme.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	return next
}
