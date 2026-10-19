// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A request log written by v0.1 (schema v1) is upgraded in place and keeps
// its rows; new rows carry the fallback note, guard findings and user (v2–v4).
func TestMigrateFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "promptgate.db")
	db, err := open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0] + `PRAGMA user_version = 1;
		INSERT INTO requests (ts, route, status) VALUES (1, '/v1/chat/completions', 200);`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	e := ev("openai", "gpt", 200, time.Millisecond, 1, 1)
	e.Fallback, e.Guard, e.User = "anthropic 529", "pii: masked email×2", "alice"
	w, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Observe(e)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rows, err := reader(t, path).Recent(context.Background(), Filter{}, 10)
	if err != nil || len(rows) != 2 || rows[0].Fallback != "anthropic 529" || rows[1].Fallback != "" ||
		rows[0].Guard != "pii: masked email×2" || rows[1].Guard != "" || rows[0].User != "alice" || rows[1].User != "" {
		t.Errorf("rows = %+v, err = %v", rows, err)
	}
}
