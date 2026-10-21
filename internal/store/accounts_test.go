// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openAccounts(t *testing.T) *Accounts {
	t.Helper()
	a, err := OpenAccounts(filepath.Join(t.TempDir(), "sub", "pg.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func TestAccountsUsers(t *testing.T) {
	ctx := context.Background()
	a := openAccounts(t)
	if n, err := a.CountUsers(ctx); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if err := a.AddUser(ctx, "admin", "h1", true); err != nil {
		t.Fatal(err)
	}
	if err := a.AddUser(ctx, "admin", "h2", false); err == nil {
		t.Error("duplicate name must fail")
	}
	_ = a.AddUser(ctx, "bob", "hb", false)
	u, err := a.GetUser(ctx, "admin")
	if err != nil || u.Hash != "h1" || !u.MustChange || u.Created.IsZero() || !u.LastLogin.IsZero() {
		t.Fatalf("%+v %v", u, err)
	}
	if _, err := a.GetUser(ctx, "nope"); !errors.Is(err, ErrNoUser) {
		t.Errorf("unknown: %v", err)
	}
	now := time.Now()
	_ = a.RecordLogin(ctx, "admin", now)
	if u, _ := a.GetUser(ctx, "admin"); u.LastLogin.UnixMilli() != now.UnixMilli() {
		t.Errorf("last login %v", u.LastLogin)
	}
	us, _ := a.Users(ctx)
	if len(us) != 2 || us[0].Name != "admin" || us[1].Name != "bob" {
		t.Errorf("users %+v", us)
	}

	// A new password ends the user's sessions, not others'.
	_ = a.CreateSession(ctx, []byte("s-admin"), "admin", now)
	_ = a.CreateSession(ctx, []byte("s-bob"), "bob", now)
	if err := a.SetPassword(ctx, "admin", "h3", false); err != nil {
		t.Fatal(err)
	}
	if u, _ := a.GetUser(ctx, "admin"); u.Hash != "h3" || u.MustChange {
		t.Errorf("after SetPassword: %+v", u)
	}
	if _, err := a.GetSession(ctx, []byte("s-admin")); !errors.Is(err, ErrNoSession) {
		t.Error("admin's session must end")
	}
	if _, err := a.GetSession(ctx, []byte("s-bob")); err != nil {
		t.Error("bob's session must stay")
	}
	if err := a.SetPassword(ctx, "nope", "h", false); !errors.Is(err, ErrNoUser) {
		t.Errorf("unknown SetPassword: %v", err)
	}
	if err := a.RemoveUser(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetSession(ctx, []byte("s-bob")); !errors.Is(err, ErrNoSession) {
		t.Error("a removed user's sessions must end")
	}
	if err := a.RemoveUser(ctx, "bob"); !errors.Is(err, ErrNoUser) {
		t.Errorf("remove twice: %v", err)
	}
}

func TestAccountsSessionsAndAudit(t *testing.T) {
	ctx := context.Background()
	a := openAccounts(t)
	t0 := time.Now().Add(-time.Hour)
	_ = a.CreateSession(ctx, []byte("old"), "admin", t0.Add(-8*24*time.Hour))
	_ = a.CreateSession(ctx, []byte("idle"), "admin", t0)
	_ = a.CreateSession(ctx, []byte("live"), "admin", t0)
	_ = a.TouchSession(ctx, []byte("live"), time.Now())
	s, err := a.GetSession(ctx, []byte("live"))
	if err != nil || s.User != "admin" || !s.Seen.After(s.Created) {
		t.Fatalf("%+v %v", s, err)
	}
	if err := a.PruneSessions(ctx, time.Now().Add(-30*time.Minute), time.Now().Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for tok, alive := range map[string]bool{"old": false, "idle": false, "live": true} {
		if _, err := a.GetSession(ctx, []byte(tok)); (err == nil) != alive {
			t.Errorf("%s: %v", tok, err)
		}
	}
	_ = a.DeleteSession(ctx, []byte("live"))
	if _, err := a.GetSession(ctx, []byte("live")); err == nil {
		t.Error("deleted session")
	}

	_ = a.Audit(ctx, AuditEntry{User: "admin", Action: "login", IP: "127.0.0.1"})
	_ = a.Audit(ctx, AuditEntry{User: "cli", Action: "password", Detail: "admin"})
	log, err := a.AuditLog(ctx, 10)
	if err != nil || len(log) != 2 || log[0].Action != "password" || log[1].IP != "127.0.0.1" || log[0].Time.IsZero() {
		t.Errorf("%+v %v", log, err)
	}
}

func TestAuditPage(t *testing.T) {
	ctx := context.Background()
	a := openAccounts(t)
	for i, e := range []AuditEntry{{User: "admin", Action: "login"}, {User: "bob", Action: "login"}, {User: "admin", Action: "config_write"}} {
		e.Time = time.Now().Add(time.Duration(i) * time.Second)
		_ = a.Audit(ctx, e)
	}
	all, _ := a.AuditPage(ctx, AuditFilter{}, 10)
	if len(all) != 3 || all[0].Action != "config_write" {
		t.Fatalf("%+v", all)
	}
	if got, _ := a.AuditPage(ctx, AuditFilter{User: "admin"}, 10); len(got) != 2 {
		t.Errorf("by user: %d", len(got))
	}
	if got, _ := a.AuditPage(ctx, AuditFilter{Action: "login", BeforeID: all[1].ID}, 10); len(got) != 1 || got[0].User != "admin" {
		t.Errorf("by action, paged: %+v", got)
	}
	if acts, _ := a.AuditActions(ctx); len(acts) != 2 || acts[0] != "config_write" {
		t.Errorf("actions %v", acts)
	}
}
