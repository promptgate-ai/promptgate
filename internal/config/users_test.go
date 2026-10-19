// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"slices"
	"strings"
	"testing"
)

func TestUsersDefaultsAndYAML(t *testing.T) {
	d := Default().Users
	if !slices.Equal(d.Sources, []string{"header", "openai", "anthropic"}) || d.Header != "X-PromptGate-User" ||
		d.MaxLength != 128 || d.Log != "plain" || d.Forward != "off" || d.Passthrough != UsersOptional {
		t.Errorf("defaults = %+v", d)
	}
	path := write(t, `users:
  sources: [anthropic, header]
  header: X-End-User
  max_length: 64
  log: hashed
  hash_key: ${UKEY}
  forward: hashed
  passthrough: ignore
keys:
  - name: shop
    hash: sha256:`+strings.Repeat("a", 64)+`
    users: required
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(map[string]string{"UKEY": "0123456789abcdef"})})
	if err != nil {
		t.Fatal(err)
	}
	u := cfg.Users
	if !slices.Equal(u.Sources, []string{"anthropic", "header"}) || u.Header != "X-End-User" || u.MaxLength != 64 ||
		u.Log != "hashed" || u.HashKey != "0123456789abcdef" || u.Forward != "hashed" || u.Passthrough != UsersIgnore {
		t.Errorf("users = %+v", u)
	}
	if cfg.Keys[0].Users != UsersRequired {
		t.Errorf("key policy = %q", cfg.Keys[0].Users)
	}
	// An empty list turns attribution off instead of falling back.
	cfg, _, err = Load(Options{Path: write(t, "users:\n  sources: []\n"), Getenv: env(nil)})
	if err != nil || cfg.Users.Sources == nil || len(cfg.Users.Sources) != 0 {
		t.Errorf("empty sources: %v %v", cfg.Users.Sources, err)
	}
}

func TestUsersInvalid(t *testing.T) {
	key := "keys:\n  - name: k\n    hash: sha256:" + strings.Repeat("b", 64) + "\n    users: maybe\n"
	bad := map[string]string{
		`users.sources: "cookie" is not one of`:         "users:\n  sources: [header, cookie]\n",
		`users.sources: "openai" listed twice`:          "users:\n  sources: [openai, openai]\n",
		`users.header: "Authorization" is not a usable`: "users:\n  header: Authorization\n",
		`users.header: "X User" is not a usable`:        "users:\n  header: X User\n",
		"users.max_length: must be 1–1024":              "users:\n  max_length: 5000\n",
		`users.log: "sha" is not one of plain, hashed`:  "users:\n  log: sha\n",
		`users.forward: "on" is not one of off`:         "users:\n  forward: on\n",
		"users.hash_key: at least 16 characters":        "users:\n  forward: hashed\n  hash_key: short\n",
		`users.passthrough: "never" is not one of`:      "users:\n  passthrough: never\n",
		`keys[0] (k): users: "maybe" is not one of`:     key,
		"keys[0] (k): users: required needs at least":   "users:\n  sources: []\n" + strings.Replace(key, "maybe", "required", 1),
		"users.passthrough: required needs at least":    "users:\n  sources: []\n  passthrough: required\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}

func TestValidUserID(t *testing.T) {
	for _, id := range []string{"42", "3f2b8c1e-7d4a-4f6b-9c2e-1a5d8e7f6b3c", "auth0|abc123", "ana@example.com",
		"org:acme/user:7", "dXNlcg==", "a+b_c.d"} {
		if !ValidUserID(id, 128) {
			t.Errorf("%q must be valid", id)
		}
	}
	for _, id := range []string{"", "has space", "comma,id", `quote"`, "tab\t", "new\nline", "nul\x00", "ümlaut",
		strings.Repeat("x", 129)} {
		if ValidUserID(id, 128) {
			t.Errorf("%q must be invalid", id)
		}
	}
}
