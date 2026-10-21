// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/notices"
	"github.com/promptgate-ai/promptgate/internal/password"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// settingsPage is the settings overview, the users list included.
type settingsPage struct {
	Facts, Paths [][2]string
	Users        []userRow
	Me           string
	NewUser      string // a user just added or reset
	NewPassword  string // shown once
	Error        string
}

type userRow struct {
	Name, Created, LastLogin string
	MustChange               bool
}

func (u *UI) settings(w http.ResponseWriter, r *http.Request, s *session) {
	p, err := u.settingsData(r, s)
	if err != nil {
		u.fail(w, "settings", err)
		return
	}
	u.render(w, r, s, http.StatusOK, "settings", page{Title: "Settings", Active: "settings", Data: p})
}

func (u *UI) settingsData(r *http.Request, s *session) (*settingsPage, error) {
	snap := u.opts.Snapshot()
	cfg := snap.Config
	v := version.Get()
	p := &settingsPage{Me: s.user,
		Facts: [][2]string{
			{"Version", fmt.Sprintf("%s (%s, built %s)", v.Version, v.Commit, v.Date)},
			{"Runs on", fmt.Sprintf("%s/%s, %s", runtime.GOOS, runtime.GOARCH, v.Go)},
			{"Gateway", u.opts.GatewayURL},
			{"Up for", uptime(u.now().Sub(u.opts.Started))},
			{"Price table", fmt.Sprintf("%s models, from %s", count(int64(snap.Pricing.Len())), snap.Pricing.Generated)},
		},
		Paths: [][2]string{
			{"Config file", u.opts.ConfigPath},
			{"Keys file", cfg.KeysPath(u.opts.ConfigPath)},
			{"Endpoints", cfg.EndpointsPath(u.opts.ConfigPath)},
			{"Evals", filepath.Join(filepath.Dir(u.opts.ConfigPath), "evals")},
			{"Backups of changed files", configedit.BackupDir(filepath.Dir(u.opts.ConfigPath))},
			{"Request log", u.opts.LogPath},
		}}
	users, err := u.opts.Accounts.Users(r.Context())
	if err != nil {
		return nil, err
	}
	for _, x := range users {
		row := userRow{Name: x.Name, Created: x.Created.Format("2 Jan 2006"), LastLogin: "never", MustChange: x.MustChange}
		if !x.LastLogin.IsZero() {
			row.LastLogin = since(x.LastLogin, u.now())
		}
		p.Users = append(p.Users, row)
	}
	return p, nil
}

func (u *UI) licenses(w http.ResponseWriter, r *http.Request, s *session) {
	u.render(w, r, s, http.StatusOK, "licenses", page{Title: "Licenses", Active: "settings", Data: notices.Text})
}

// userAction adds a user, resets a password or removes a user. New and
// reset passwords are random, shown once and must be changed at the next
// sign-in.
func (u *UI) userAction(w http.ResponseWriter, r *http.Request, s *session) {
	ctx := r.Context()
	action, name := r.PathValue("action"), r.PathValue("name")
	if action == "" {
		action, name = "add", r.PostFormValue("name")
	}
	var pw, msg string
	acc := u.opts.Accounts
	switch action {
	case "add", "reset":
		if action == "add" && !keyNameRe.MatchString(name) {
			msg = "Names use letters, digits, . _ @ and -, up to 64 characters."
			break
		}
		if action == "reset" && name == s.user {
			msg = "Use Change password for your own account."
			break
		}
		pw = password.Random(20)
		h, err := password.Hash(pw)
		if err != nil {
			u.fail(w, "user", err)
			return
		}
		if action == "add" {
			if _, err := acc.GetUser(ctx, name); err == nil {
				msg = "A user named " + name + " exists already."
				break
			}
			err = acc.AddUser(ctx, name, h, true)
		} else {
			err = acc.SetPassword(ctx, name, h, true)
		}
		if errors.Is(err, store.ErrNoUser) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			u.fail(w, "user", err)
			return
		}
		u.audit(r, s.user, map[string]string{"add": "user_add", "reset": "user_reset"}[action], name)
	case "remove":
		n, err := acc.CountUsers(ctx)
		switch {
		case err != nil:
			u.fail(w, "user", err)
			return
		case name == s.user:
			msg = "You can't remove yourself — sign in as another user to do that."
		case n <= 1:
			msg = "That is the last user."
		default:
			if err := acc.RemoveUser(ctx, name); errors.Is(err, store.ErrNoUser) {
				http.NotFound(w, r)
				return
			} else if err != nil {
				u.fail(w, "user", err)
				return
			}
			u.audit(r, s.user, "user_remove", name)
			u.redirect(w, r, "/settings?done=user_removed")
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	p, err := u.settingsData(r, s)
	if err != nil {
		u.fail(w, "settings", err)
		return
	}
	status := http.StatusOK
	if msg != "" {
		p.Error, status, pw = msg, http.StatusUnprocessableEntity, ""
	}
	p.NewUser, p.NewPassword = name, pw
	u.render(w, r, s, status, "settings", page{Title: "Settings", Active: "settings", Data: p})
}
