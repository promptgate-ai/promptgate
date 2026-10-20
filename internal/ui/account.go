// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/password"
)

// passwordForm is the change-password page's data.
type passwordForm struct {
	Error      string
	MustChange bool
	MinLength  int
}

func (u *UI) passwordPage(w http.ResponseWriter, r *http.Request, s *session) {
	u.render(w, r, s, http.StatusOK, "password", page{Title: "Change password",
		Data: passwordForm{MustChange: s.mustChange, MinLength: password.MinLength}})
}

func (u *UI) changePassword(w http.ResponseWriter, r *http.Request, s *session) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	current, next := r.PostFormValue("current"), r.PostFormValue("new")
	form := passwordForm{MustChange: s.mustChange, MinLength: password.MinLength}
	key := "u:" + strings.ToLower(s.user)
	answer := func(status int, msg string) {
		form.Error = msg
		u.render(w, r, s, status, "password", page{Title: "Change password", Data: form})
	}
	if blocked, _ := u.throttle.blocked(key, failsPerUser); blocked {
		answer(http.StatusTooManyRequests, "Too many wrong passwords. Try again later.")
		return
	}
	if !u.verify(r.Context(), s.user, current) {
		u.throttle.fail(key)
		u.audit(r, s.user, "password_failed", "")
		answer(http.StatusUnprocessableEntity, "Your current password is wrong.")
		return
	}
	switch err := password.Check(next); {
	case err != nil:
		answer(http.StatusUnprocessableEntity, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	case next == current:
		answer(http.StatusUnprocessableEntity, "Choose a password different from the current one.")
		return
	case next != r.PostFormValue("confirm"):
		answer(http.StatusUnprocessableEntity, "The new passwords don't match.")
		return
	}
	h, err := password.Hash(next)
	if err != nil {
		u.fail(w, "password hash", err)
		return
	}
	// Ends every session of the user — other browsers sign in again —
	// then keeps this one signed in.
	if err := u.opts.Accounts.SetPassword(r.Context(), s.user, h, false); err != nil {
		u.fail(w, "password change", err)
		return
	}
	if err := u.startSession(w, r, s.user); err != nil {
		u.fail(w, "sign-in", err)
		return
	}
	u.throttle.clear(key)
	u.audit(r, s.user, "password", "")
	if u.opts.PasswordChanged != nil {
		u.opts.PasswordChanged(s.user)
	}
	u.redirect(w, r, "/?done=password")
}
