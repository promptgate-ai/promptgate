// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

func TestVersionsAndBodies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "promptgate.db")
	w, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour)
	if err := w.RecordVersions([]Version{{Endpoint: "e", Version: "aaa", FirstSeen: t0, Config: []byte(`{"model":"a"}`)}}); err != nil {
		t.Fatal(err)
	}
	// A reload records the same version again: its first sighting stays.
	_ = w.RecordVersions([]Version{{Endpoint: "e", Version: "aaa", FirstSeen: time.Now(), Config: []byte(`{}`)},
		{Endpoint: "e", Version: "bbb", FirstSeen: time.Now(), Config: []byte(`{"model":"b"}`)}})
	e := ev("openai", "m", 200, time.Millisecond, 1, 1)
	e.Extra = &event.Extra{Endpoint: "e", EndpointVersion: "bbb", RequestBody: []byte(`{"q":1}`), ResponseBody: []byte(`{"a":2}`)}
	w.Observe(e)
	plain := ev("openai", "m", 200, time.Millisecond, 1, 1)
	w.Observe(plain)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := reader(t, path)
	vs, err := r.History(context.Background(), "e")
	if err != nil || len(vs) != 2 || vs[0].Version != "bbb" || vs[0].Requests != 1 || vs[1].Requests != 0 ||
		string(vs[1].Config) != `{"model":"a"}` || vs[1].FirstSeen.UnixMilli() != t0.UnixMilli() {
		t.Fatalf("history %+v %v", vs, err)
	}
	row, req, resp, err := r.Get(context.Background(), 1)
	if err != nil || row.Endpoint != "e" || string(req) != `{"q":1}` || string(resp) != `{"a":2}` {
		t.Errorf("get: %+v %s %s %v", row, req, resp, err)
	}
	if _, req, _, _ := r.Get(context.Background(), 2); req != nil {
		t.Errorf("no body logged: %q", req)
	}
	if _, _, _, err := r.Get(context.Background(), 9); !errors.Is(err, ErrNoRow) {
		t.Errorf("missing row: %v", err)
	}
}
