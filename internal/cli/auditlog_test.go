// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestCLIChangesAreAudited(t *testing.T) {
	h := newHarness(t, nil)
	for _, args := range [][]string{
		{"keys", "create", "ci"}, {"keys", "revoke", "ci"}, {"keys", "enable", "ci"}, {"keys", "delete", "ci"},
	} {
		if code := h.run(args...); code != 0 {
			t.Fatalf("%v: %s", args, h.err)
		}
	}
	plain := keyRe.FindString(h.out.String())
	if _, err := os.Stat(filepath.Join(filepath.Dir(h.configPath()), secretbox.FileName)); err != nil {
		t.Fatalf("the signing key lives next to the config: %v", err)
	}
	l, _ := h.app.load()
	path, _ := h.app.logPath(l.cfg)
	trail, err := h.app.openAudit("", path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer trail.Close()
	rows, _ := trail.Page(context.Background(), store.AuditFilter{Actor: "cli"}, 10)
	var acts []string
	for _, r := range rows {
		acts = append(acts, r.Action)
		if plain != "" && strings.Contains(r.Detail, plain) {
			t.Error("a key reached the audit trail")
		}
	}
	if strings.Join(acts, ",") != "key.deleted,key.enabled,key.disabled,key.created" || rows[3].Detail != "ci in keys.yaml" {
		t.Fatalf("audited %v %+v", acts, rows)
	}
	if c, err := trail.Verify(context.Background()); err != nil || !c.OK() || c.Entries != 4 {
		t.Fatalf("verify %+v %v", c, err)
	}
}

func TestCLIAuditOffWithoutLog(t *testing.T) {
	h := newHarness(t, nil)
	_ = os.MkdirAll(filepath.Dir(h.configPath()), 0o700)
	_ = os.WriteFile(h.configPath(), []byte("logging:\n  store: off\n"), 0o600)
	if code := h.run("keys", "create", "ci"); code != 0 || strings.Contains(h.err.String(), "audit") {
		t.Fatalf("create: %d %s", code, h.err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(h.configPath()), secretbox.FileName)); err == nil {
		t.Fatal("no trail, no key file")
	}
}
