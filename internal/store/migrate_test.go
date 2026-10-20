// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

// A request log written by v0.1 (schema v1) is upgraded in place and keeps
// its rows and rollups; new rows carry the fallback note, guard findings,
// user, endpoint, route, session and cache hits (v2–v8).
func TestMigrateFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "promptgate.db")
	minute := strconv.FormatInt(time.Now().Unix()/60-10, 10)
	db, err := open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0] + `PRAGMA user_version = 1;
		INSERT INTO requests (ts, route, status) VALUES (1, '/v1/chat/completions', 200);
		INSERT INTO rollups VALUES (` + minute + `, 'openai', 'gpt', 'ci', 3, 0, 7, 0, 0, 0.5, 0, x'', x'');`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	e := ev("openai", "gpt", 200, time.Millisecond, 1, 1)
	e.Fallback, e.Guard, e.User = "anthropic 529", "pii: masked email×2", "alice"
	e.Extra = &event.Extra{Endpoint: "summarize", EndpointVersion: "0123456789ab", Rule: "long", Session: "s_x", CacheHit: true}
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
		rows[0].Guard != "pii: masked email×2" || rows[1].Guard != "" || rows[0].User != "alice" || rows[1].User != "" ||
		rows[0].Endpoint != "summarize" || rows[0].EndpointVersion != "0123456789ab" || rows[0].Rule != "long" || rows[0].Session != "s_x" || !rows[0].CacheHit || rows[1].CacheHit || rows[1].Endpoint != "" {
		t.Errorf("rows = %+v, err = %v", rows, err)
	}
	stats, err := reader(t, path).Stats(context.Background(), time.Now().Add(-time.Hour), "endpoint")
	if err != nil || len(stats) != 2 {
		t.Fatalf("stats by endpoint = %+v, %v", stats, err)
	}
	for _, s := range stats {
		if (s.Group == "" && s.Requests != 3) || (s.Group == "summarize" && s.Requests != 1) {
			t.Errorf("old rollups keep their counts under no endpoint: %+v", s)
		}
	}
}
