// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
)

var keyRe = regexp.MustCompile(`pg_[A-Za-z0-9_-]{43}`)

func TestKeysLifecycle(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("keys", "list"); code != 0 || !strings.Contains(h.out.String(), "No keys yet") {
		t.Fatalf("empty list: %s %s", h.out, h.err)
	}
	if code := h.run("keys", "create", "laptop", "--provider", "openai", "--provider", "anthropic"); code != 0 {
		t.Fatalf("create: %s", h.err)
	}
	plain := keyRe.FindString(h.out.String())
	if plain == "" || strings.Count(h.out.String(), plain) != 3 {
		t.Fatalf("key not printed: %s", h.out)
	}
	keysPath := filepath.Join(filepath.Dir(h.configPath()), "keys.yaml")
	raw, _ := os.ReadFile(keysPath)
	if strings.Contains(string(raw), plain) || !strings.Contains(string(raw), auth.Hash(plain)) {
		t.Fatal("keys file must hold the hash, never the key")
	}
	if code := h.run("keys", "create", "laptop"); code != 1 || !strings.Contains(h.err.String(), "already exists") {
		t.Errorf("duplicate: %s", h.err)
	}
	if code := h.run("keys", "create", "x", "--provider", "nope"); code != 1 {
		t.Error("unknown provider must fail")
	}

	h.run("keys", "list", "--json")
	var rows []keyRow
	if err := json.Unmarshal(h.out.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].Status != "active" || len(rows[0].Providers) != 2 {
		t.Fatalf("json list = %s (%v)", h.out, err)
	}
	if code := h.run("keys", "revoke", "laptop"); code != 0 {
		t.Fatal(h.err.String())
	}
	h.run("keys", "list")
	if !strings.Contains(h.out.String(), "revoked") || !strings.Contains(h.out.String(), "openai, anthropic") {
		t.Errorf("list after revoke: %s", h.out)
	}
	if code := h.run("keys", "enable", "laptop"); code != 0 {
		t.Fatal(h.err.String())
	}
	if code := h.run("keys", "delete", "laptop"); code != 0 {
		t.Fatal(h.err.String())
	}
	if code := h.run("keys", "delete", "laptop"); code != 1 || !strings.Contains(h.err.String(), "no key named") {
		t.Errorf("delete missing: %s", h.err)
	}
}

func TestKeysInConfigAreReadOnly(t *testing.T) {
	h := newHarness(t, nil)
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "keys:\n  - name: ci\n    hash: " + auth.Hash("pg_ci") + "\n"
	if err := os.WriteFile(h.configPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h.run("keys", "list")
	if !strings.Contains(h.out.String(), "config") || !strings.Contains(h.out.String(), "all") {
		t.Errorf("inline key listing: %s", h.out)
	}
	for _, cmd := range []string{"revoke", "delete"} {
		if code := h.run("keys", cmd, "ci"); code != 1 || !strings.Contains(h.err.String(), "defined in the config file") {
			t.Errorf("%s inline key: %s", cmd, h.err)
		}
	}
	if code := h.run("keys", "create", "ci"); code != 1 {
		t.Error("name clash with inline key must fail")
	}
}

func TestKeysCommandsSurfaceConfigErrors(t *testing.T) {
	h := newHarness(t, nil)
	for _, args := range [][]string{{"keys", "list"}, {"keys", "create", "x"}, {"keys", "revoke", "x"}} {
		if code := h.run(append(args, "--provider", "nope")...); code != 1 {
			t.Errorf("%v must fail on a broken config", args)
		}
	}
}

func TestSetupCreatesDefaultKeyOnce(t *testing.T) {
	h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-proj-x"})
	if code := h.run("setup"); code != 0 {
		t.Fatal(h.err.String())
	}
	if !keyRe.MatchString(h.out.String()) || !strings.Contains(h.out.String(), `Created key "default"`) {
		t.Fatalf("no default key: %s", h.out)
	}
	keys, _ := config.LoadKeysFile(filepath.Join(filepath.Dir(h.configPath()), "keys.yaml"))
	if len(keys) != 1 || keys[0].Name != "default" {
		t.Fatalf("keys = %+v", keys)
	}
	if code := h.run("setup", "--force"); code != 0 || keyRe.MatchString(h.out.String()) {
		t.Error("re-running setup must not create another key")
	}

	h2 := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-proj-x"})
	if h2.run("setup", "--no-key"); keyRe.MatchString(h2.out.String()) {
		t.Error("--no-key must skip key creation")
	}
	h3 := newHarness(t, nil)
	if h3.run("setup"); keyRe.MatchString(h3.out.String()) {
		t.Error("without a provider key there is nothing for a pg_ key to use")
	}
}

func TestKeysUserPolicy(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("keys", "create", "shop", "--users", "required"); code != 0 {
		t.Fatalf("create: %s", h.err)
	}
	h.run("keys", "create", "plain")
	raw, _ := os.ReadFile(filepath.Join(filepath.Dir(h.configPath()), "keys.yaml"))
	if strings.Count(string(raw), "users:") != 1 || !strings.Contains(string(raw), "users: required") {
		t.Errorf("only non-default policies are written:\n%s", raw)
	}
	h.run("keys", "list")
	if out := h.out.String(); !strings.Contains(out, "USERS") || !regexp.MustCompile(`shop\s+active\s+all\s+all\s+all\s+all\s+full\s+none\s+required`).MatchString(out) ||
		!regexp.MustCompile(`plain\s+active\s+all\s+all\s+all\s+all\s+full\s+none\s+optional`).MatchString(out) {
		t.Errorf("list: %s", out)
	}
	if code := h.run("keys", "create", "x", "--users", "maybe"); code != 1 || !strings.Contains(h.err.String(), `--users: "maybe" is not one of`) {
		t.Errorf("bad policy: %d %s", code, h.err)
	}
}

func TestKeysCreateMCPAndControl(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(t, "mcp:\n  servers:\n    docs: { url: \"https://docs.example/mcp\" }\n", nil)
	if code := h.run("keys", "create", "ops", "--mcp", "docs", "--mcp", "endpoint", "--control", "read"); code != 0 {
		t.Fatal(h.err)
	}
	h.run("keys", "list", "--json")
	if !strings.Contains(h.out.String(), `"mcp":["docs","endpoint"],"apis":null,"control":"read"`) {
		t.Errorf("list: %s", h.out)
	}
	if code := h.run("keys", "create", "x", "--mcp", "ghost"); code != 1 || !strings.Contains(h.err.String(), `unknown MCP server "ghost"`) {
		t.Errorf("unknown server: %d %s", code, h.err)
	}
	if code := h.run("keys", "create", "y", "--control", "root"); code != 1 || !strings.Contains(h.err.String(), "--control") {
		t.Errorf("bad level: %d %s", code, h.err)
	}
	h.run("keys", "list")
	if strings.Contains(h.out.String(), "x ") || strings.Contains(h.out.String(), "y ") {
		t.Errorf("refused keys are not written: %s", h.out)
	}
}

func TestKeysAccess(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(t, "apis:\n  crm: { url: https://crm.example.com }\n", nil)
	if code := h.run("keys", "create", "agent", "--access", "*=read", "--access", "api:crm=write", "--approve", "delete"); code != 0 {
		t.Fatal(h.err)
	}
	raw, _ := os.ReadFile(filepath.Join(filepath.Dir(h.configPath()), "keys.yaml"))
	if !strings.Contains(string(raw), `'*': read`) || !strings.Contains(string(raw), "api:crm: write") {
		t.Errorf("keys.yaml:\n%s", raw)
	}
	h.run("keys", "list")
	if !strings.Contains(h.out.String(), "*=read,api:crm=write approve:delete") {
		t.Errorf("list: %s", h.out)
	}
	for args, want := range map[string]string{
		"--access=*":              `write ref=level`,
		"--access=*=admin":        `level must be read, write or full`,
		"--access=api:gone=read":  `unknown API "gone"`,
		"--access=mcp:nope=write": `unknown MCP server "nope"`,
		"--approve=read":          `--approve: "read" is not one of write, delete, off`,
	} {
		if code := h.run("keys", "create", "x", args); code != 1 || !strings.Contains(h.err.String(), want) {
			t.Errorf("%s: %d %s", args, code, h.err)
		}
	}
}
