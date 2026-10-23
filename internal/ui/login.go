// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/password"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// loginForm is the sign-in page's data.
type loginForm struct{ Name, Next, Error string }

func (u *UI) loginPage(w http.ResponseWriter, r *http.Request) {
	if u.current(r) != nil {
		u.redirect(w, r, "/")
		return
	}
	u.renderGuest(w, http.StatusOK, loginForm{Next: safeNext(r.URL.Query().Get("next"))})
}

func (u *UI) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	name := strings.TrimSpace(r.PostFormValue("name"))
	form := loginForm{Name: name, Next: safeNext(r.PostFormValue("next"))}
	ip := u.clientIP(r)
	for _, k := range []struct {
		key   string
		limit int
		who   string
	}{{"ip:" + ip, failsPerIP, "this address"}, {"u:" + strings.ToLower(name), failsPerUser, "this user"}} {
		if blocked, wait := u.throttle.blocked(k.key, k.limit); blocked {
			form.Error = fmt.Sprintf("Too many failed sign-ins for %s. Try again in %d minutes.", k.who, int(math.Ceil(wait.Minutes())))
			w.Header().Set("Retry-After", fmt.Sprint(int(math.Ceil(wait.Seconds()))))
			u.renderGuest(w, http.StatusTooManyRequests, form)
			return
		}
	}
	if !u.verify(r.Context(), name, r.PostFormValue("password")) {
		u.throttle.fail("ip:" + ip)
		u.throttle.fail("u:" + strings.ToLower(name))
		u.audit(r, name, "login_failed", "")
		form.Error = "Wrong name or password."
		u.renderGuest(w, http.StatusUnauthorized, form)
		return
	}
	u.throttle.clear("u:" + strings.ToLower(name))
	if err := u.startSession(w, r, name); err != nil {
		u.fail(w, "sign-in", err)
		return
	}
	now := u.now()
	ctx := r.Context()
	_ = u.opts.Accounts.RecordLogin(ctx, name, now)
	_ = u.opts.Accounts.PruneSessions(ctx, now.Add(-u.opts.SessionTTL), now.Add(-maxSessionAge))
	u.audit(r, name, "login", "")
	u.redirect(w, r, form.Next)
}

// verify checks a user's password. Unknown users cost as much time as
// wrong passwords, and only a few hashes run at once, so sign-in
// attempts can't starve the gateway of CPU.
func (u *UI) verify(ctx context.Context, name, pw string) bool {
	select {
	case u.hashing <- struct{}{}:
		defer func() { <-u.hashing }()
	case <-ctx.Done():
		return false
	}
	usr, err := u.opts.Accounts.GetUser(ctx, name)
	if err != nil || len(name) > 64 || len(pw) > password.MaxLength*4 {
		password.Burn(pw)
		return false
	}
	ok, err := password.Verify(usr.Hash, pw)
	return ok && err == nil
}

func (u *UI) logout(w http.ResponseWriter, r *http.Request, s *session) {
	_ = u.opts.Accounts.DeleteSession(r.Context(), s.hash)
	http.SetCookie(w, u.cookie("", -1))
	u.audit(r, s.user, "logout", "")
	u.redirect(w, r, "/login")
}

func (u *UI) clientIP(r *http.Request) string {
	if a := clientip.From(r, u.opts.TrustedProxies); a.IsValid() {
		return a.String()
	}
	return "unknown"
}

// audit records a sign-in event or change by user; a failure is logged,
// never shown to the user.
func (u *UI) audit(r *http.Request, user, action, detail string) {
	if len(user) > 64 {
		user = user[:64]
	}
	err := u.opts.Audit.Record(r.Context(), audit.Entry{
		Time: u.now(), Actor: "ui:" + user, Action: action, Detail: detail, IP: u.clientIP(r),
	})
	if err != nil {
		u.opts.Log.Error("ui: audit failed", "action", action, "err", err)
	}
}

// fail answers an internal error without details.
func (u *UI) fail(w http.ResponseWriter, what string, err error) {
	u.opts.Log.Error("ui: "+what+" failed", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// EnsureAdmin creates the first user, "admin", with a random password
// that must be changed at the first sign-in. It returns the password,
// or "" when users already exist.
func EnsureAdmin(ctx context.Context, a *store.Accounts, log *audit.Log) (string, error) {
	n, err := a.CountUsers(ctx)
	if err != nil || n > 0 {
		return "", err
	}
	pw := password.Random(20)
	h, err := password.Hash(pw)
	if err != nil {
		return "", err
	}
	if err := a.AddUser(ctx, "admin", h, true); err != nil {
		return "", err
	}
	log.Recorder()(ctx, audit.Entry{Time: time.Now(), Actor: "gateway", Action: "user.created", Detail: "admin (first start)"})
	return pw, nil
}
