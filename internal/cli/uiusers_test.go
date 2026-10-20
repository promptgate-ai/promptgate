// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/password"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// uiHarness has a config whose request log lies in a temp dir.
func uiHarness(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t, nil)
	db := filepath.Join(h.home, "data", "pg.db")
	cfg := filepath.Join(h.home, "pg.yaml")
	if err := os.WriteFile(cfg, []byte("logging:\n  store: "+db+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.configPath = cfg
	return h, db
}

func userHash(t *testing.T, db, name string) store.User {
	t.Helper()
	acc, err := store.OpenAccounts(db)
	if err != nil {
		t.Fatal(err)
	}
	defer acc.Close()
	u, err := acc.GetUser(context.Background(), name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return u
}

func TestUIUsersCommands(t *testing.T) {
	h, db := uiHarness(t)
	cfg := h.app.configPath
	run := func(args ...string) int { return h.run(append(args, "--config", cfg)...) }
	if code := run("ui", "users"); code != 0 || !strings.Contains(h.out.String(), "No users yet") {
		t.Fatalf("empty list: %d %s %s", code, h.out, h.err)
	}

	// Without a terminal and without --password-stdin: a random one.
	if code := run("ui", "users", "add", "admin"); code != 0 {
		t.Fatalf("add: %s", h.err)
	}
	m := regexp.MustCompile(`admin's password: (\S+)`).FindStringSubmatch(h.out.String())
	if m == nil {
		t.Fatalf("no password printed: %s", h.out)
	}
	if u := userHash(t, db, "admin"); !u.MustChange {
		t.Error("a generated password must be changed")
	} else if ok, _ := password.Verify(u.Hash, m[1]); !ok {
		t.Error("printed password doesn't match")
	}
	if code := run("ui", "users", "add", "admin"); code != 1 || !strings.Contains(h.err.String(), "already exists") {
		t.Errorf("duplicate: %d %s", code, h.err)
	}
	if code := run("ui", "users", "add", "bad name"); code != 1 || !strings.Contains(h.err.String(), "not a valid name") {
		t.Errorf("bad name: %d", code)
	}

	// From stdin, and the first-start file goes away.
	_ = os.WriteFile(filepath.Join(filepath.Dir(db), initialPasswordFile), []byte("x\n"), 0o600)
	h.app.In = strings.NewReader("my own password\n")
	if code := run("ui", "passwd", "admin", "--password-stdin"); code != 0 {
		t.Fatalf("passwd: %s", h.err)
	}
	if u := userHash(t, db, "admin"); u.MustChange {
		t.Error("an own password needn't be changed")
	} else if ok, _ := password.Verify(u.Hash, "my own password"); !ok {
		t.Error("stdin password not set")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(db), initialPasswordFile)); err == nil {
		t.Error("the first-start password file must go")
	}
	h.app.In = strings.NewReader("short\n")
	if code := run("ui", "passwd", "admin", "--password-stdin"); code != 1 || !strings.Contains(h.err.String(), "at least 12") {
		t.Errorf("short: %d %s", code, h.err)
	}
	if code := run("ui", "passwd", "nobody"); code != 1 || !strings.Contains(h.err.String(), "no user named") {
		t.Errorf("unknown: %d", code)
	}

	// In a terminal: typed twice.
	h.app.Terminal = func() bool { return true }
	h.app.In = strings.NewReader("")
	answers := []string{"typed password!", "typed password!"}
	h.app.ReadSecret = func() (string, error) { a := answers[0]; answers = answers[1:]; return a, nil }
	if code := run("ui", "users", "add", "bob"); code != 0 || !strings.Contains(h.out.String(), "Added bob.") {
		t.Fatalf("interactive add: %d %s %s", code, h.out, h.err)
	}
	answers = []string{"one password!!", "other password"}
	if code := run("ui", "passwd", "bob"); code != 1 || !strings.Contains(h.err.String(), "don't match") {
		t.Errorf("mismatch: %d %s", code, h.err)
	}
	h.app.Terminal = nil

	if code := run("ui", "users", "list"); code != 0 || !strings.Contains(h.out.String(), "bob") || !strings.Contains(h.out.String(), "never") {
		t.Errorf("list: %s", h.out)
	}
	if code := run("ui", "users", "remove", "bob"); code != 0 {
		t.Errorf("remove: %s", h.err)
	}
	if code := run("ui", "users", "remove", "admin"); code != 1 || !strings.Contains(h.err.String(), "last user") {
		t.Errorf("last user: %d %s", code, h.err)
	}
	if code := run("ui", "users", "remove", "ghost"); code != 1 || !strings.Contains(h.err.String(), "no user named") {
		t.Errorf("ghost: %d", code)
	}
}

func TestUIUsersWithoutStore(t *testing.T) {
	h := newHarness(t, nil)
	cfg := filepath.Join(h.home, "pg.yaml")
	_ = os.WriteFile(cfg, []byte("logging:\n  store: off\n"), 0o600)
	if code := h.run("ui", "users", "--config", cfg); code != 1 || !strings.Contains(h.err.String(), "logging.store is off") {
		t.Errorf("%d %s", code, h.err)
	}
}
