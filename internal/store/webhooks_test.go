// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestWebhookQueue(t *testing.T) {
	s, err := OpenWebhooks(filepath.Join(t.TempDir(), "pg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, now := context.Background(), time.Now()
	for _, e := range []struct{ hook, id string }{{"a", "e1"}, {"a", "e2"}, {"b", "e1"}, {"a", "e1"}} {
		if ok, err := s.Enqueue(ctx, e.hook, e.id, "t", []byte("{}"), now, 10); !ok || err != nil {
			t.Fatalf("enqueue %v: %v %v", e, ok, err)
		}
	}
	due, _ := s.Due(ctx, now)
	if len(due) != 2 || due[0].Hook != "a" || due[0].EventID != "e1" || due[1].Hook != "b" {
		t.Fatalf("heads %+v (a duplicate event must stay one delivery)", due)
	}
	// a's head backs off: its next event waits behind it.
	d := due[0]
	d.Attempts, d.NextAt, d.LastStatus, d.LastError = 1, now.Add(time.Minute), 503, "answered 503"
	if err := s.Finish(ctx, d); err != nil {
		t.Fatal(err)
	}
	if due, _ := s.Due(ctx, now); len(due) != 1 || due[0].Hook != "b" {
		t.Fatalf("after backoff %+v", due)
	}
	if next, ok, _ := s.NextDue(ctx); !ok || next.After(now.Add(time.Second)) {
		t.Fatalf("next due %v %v (b is due now)", next, ok)
	}
	if ok, _ := s.Enqueue(ctx, "a", "e3", "t", nil, now, 2); ok {
		t.Fatal("a full queue took another event")
	}
	if n, _ := s.FailOrphans(ctx, []string{"a"}, now); n != 1 {
		t.Fatalf("orphans %d", n)
	}
	d.State, d.DoneAt = DeliveryDelivered, now.Add(-40*24*time.Hour)
	_ = s.Finish(ctx, d)
	if n, _ := s.PruneDeliveries(ctx, now.Add(-30*24*time.Hour)); n != 1 {
		t.Fatalf("pruned %d", n)
	}
	if due, _ := s.Due(ctx, now.Add(time.Hour)); len(due) != 1 || due[0].EventID != "e2" {
		t.Fatalf("a's next %+v", due)
	}
	if n, _ := s.FailOrphans(ctx, nil, now); n != 1 {
		t.Fatalf("no webhooks left: %d", n)
	}
}
