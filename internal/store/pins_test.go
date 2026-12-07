// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestPins(t *testing.T) {
	s, err := OpenPins(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, now := t.Context(), time.Now().Truncate(time.Millisecond)

	if ok, err := s.Trust(ctx, "github", "search", "h1", []byte(`{"name":"search"}`), now); !ok || err != nil {
		t.Fatalf("trust: %v %v", ok, err)
	}
	if ok, _ := s.Trust(ctx, "github", "search", "other", nil, now); ok {
		t.Error("a pinned tool is not trusted again")
	}
	s.Trust(ctx, "github", "merge", "m1", []byte(`{}`), now)
	s.Trust(ctx, "files", "read", "r1", []byte(`{}`), now)

	// A change is news once; the accepted definition again is not a change.
	if news, err := s.Change(ctx, "github", "search", "h2", []byte(`{"name":"search","v":2}`), now); !news || err != nil {
		t.Errorf("change: %v %v", news, err)
	}
	if news, _ := s.Change(ctx, "github", "search", "h2", nil, now); news {
		t.Error("the same change twice is no news")
	}
	if news, _ := s.Change(ctx, "github", "merge", "m1", nil, now); news {
		t.Error("the accepted definition is no change")
	}
	pins, _ := s.Pins(ctx, "github")
	if len(pins) != 2 || pins[1].Tool != "search" || pins[1].Pending != "h2" || pins[1].PendingAt != now || pins[1].Hash != "h1" {
		t.Fatalf("pins: %+v", pins)
	}
	if all, _ := s.Pins(ctx, ""); len(all) != 3 {
		t.Errorf("all servers: %d", len(all))
	}

	// Accept one tool: the change becomes the pin.
	if _, err := s.Accept(ctx, "github", "merge", "admin", now); !errors.Is(err, ErrNothingPending) {
		t.Errorf("nothing pending: %v", err)
	}
	tools, err := s.Accept(ctx, "github", "search", "admin", now)
	if err != nil || len(tools) != 1 {
		t.Fatalf("accept: %v %v", tools, err)
	}
	pins, _ = s.Pins(ctx, "github")
	if p := pins[1]; p.Hash != "h2" || p.Pending != "" || p.AcceptedBy != "admin" || string(p.Definition) != `{"name":"search","v":2}` {
		t.Errorf("accepted: %+v", p)
	}

	// Accept a whole server; a change that went away is cleared.
	s.Change(ctx, "github", "search", "h3", []byte(`{}`), now)
	s.Change(ctx, "github", "merge", "m2", []byte(`{}`), now)
	if tools, _ := s.Accept(ctx, "github", "", "admin", now); len(tools) != 2 {
		t.Errorf("accept server: %v", tools)
	}
	s.Change(ctx, "files", "read", "r2", []byte(`{}`), now)
	if err := s.Clear(ctx, "files", "read"); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Pins(ctx, "files"); p[0].Pending != "" || p[0].Hash != "r1" {
		t.Errorf("cleared: %+v", p[0])
	}
	if n, _ := s.Forget(ctx, "github", ""); n != 2 {
		t.Errorf("forget: %d", n)
	}
}
