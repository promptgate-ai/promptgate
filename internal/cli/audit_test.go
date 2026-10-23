// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestAuditCommands(t *testing.T) {
	h := newHarness(t, nil)
	for _, name := range []string{"a", "b", "c"} {
		if code := h.run("keys", "create", name); code != 0 {
			t.Fatal(h.err)
		}
	}
	if code := h.run("audit", "list"); code != 0 || !strings.Contains(h.out.String(), "key.created") ||
		strings.Count(h.out.String(), "\n") != 4 || !strings.HasPrefix(h.out.String(), "#") {
		t.Fatalf("list:\n%s %s", h.out, h.err)
	}
	if code := h.run("audit", "list", "--actor", "cli", "--action", "key.*", "-n", "1", "--json"); code != 0 ||
		strings.Count(h.out.String(), "\n") != 1 || !strings.Contains(h.out.String(), `"detail":"c in keys.yaml"`) {
		t.Fatalf("list --json:\n%s", h.out)
	}
	if code := h.run("audit", "list", "--since", "nope"); code != 1 || !strings.Contains(h.err.String(), "--since") {
		t.Fatalf("bad --since: %s", h.err)
	}
	if code := h.run("audit", "list", "--until", "2001-01-01"); code != 0 || !strings.Contains(h.out.String(), "No audit entries") {
		t.Fatalf("--until: %s", h.out)
	}
	if code := h.run("audit", "verify"); code != 0 || !strings.Contains(h.out.String(), "intact: 3 entries, #1–#3") ||
		!strings.Contains(h.out.String(), "Head: #3 ") {
		t.Fatalf("verify:\n%s %s", h.out, h.err)
	}

	out := filepath.Join(h.home, "audit.csv")
	if code := h.run("audit", "export", "--format", "csv", "-o", out); code != 0 || !strings.Contains(h.err.String(), "3 entries written") {
		t.Fatalf("export: %s", h.err)
	}
	raw, _ := os.ReadFile(out)
	if !strings.HasPrefix(string(raw), "seq,time,actor") || strings.Count(string(raw), "\n") != 4 {
		t.Fatalf("csv:\n%s", raw)
	}
	if code := h.run("audit", "export", "-o", out); code != 1 {
		t.Fatal("export overwrote a file")
	}
	if code := h.run("audit", "export", "--format", "xml"); code != 1 {
		t.Fatal("bad format accepted")
	}
	if code := h.run("audit", "list", "--action", "audit.exported"); code != 0 || !strings.Contains(h.out.String(), "3 entries as csv") {
		t.Fatalf("the export is recorded:\n%s", h.out)
	}

	// Someone with the database but not the key edits an entry.
	l, _ := h.app.load()
	path, _ := h.app.logPath(l.cfg)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE audit SET detail = 'nothing' WHERE seq = 2`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if code := h.run("audit", "verify"); code != 1 || !strings.Contains(h.out.String(), "BROKEN at entry #2") ||
		!strings.Contains(h.err.String(), "broken at entry #2") {
		t.Fatalf("tampered:\n%s %s", h.out, h.err)
	}
	var v map[string]any
	if code := h.run("audit", "verify", "--json"); code != 1 || json.Unmarshal(h.out.Bytes(), &v) != nil || v["ok"] != false ||
		v["broken_at"] != 2.0 {
		t.Fatalf("verify --json: %s", h.out)
	}
}

func TestWhen(t *testing.T) {
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"":                     {},
		"24h":                  now.Add(-24 * time.Hour),
		"30d":                  now.Add(-30 * 24 * time.Hour),
		"2026-10-01T08:00:00Z": time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC),
	} {
		if got, err := when(in, now); err != nil || !got.Equal(want) {
			t.Errorf("when(%q) = %v %v", in, got, err)
		}
	}
	if got, _ := when("2026-10-01", now); got.Day() != 1 || got.Hour() != 0 {
		t.Errorf("date = %v", got)
	}
}

func TestAuditWithoutLog(t *testing.T) {
	h := newHarness(t, nil)
	_ = os.MkdirAll(filepath.Dir(h.configPath()), 0o700)
	_ = os.WriteFile(h.configPath(), []byte("logging:\n  store: off\n"), 0o600)
	if code := h.run("audit", "verify"); code != 1 || !strings.Contains(h.err.String(), "logging.store is off") {
		t.Fatalf("%s", h.err)
	}
}
