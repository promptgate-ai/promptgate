// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestWebhookInspection(t *testing.T) {
	s, err := OpenWebhooks(filepath.Join(t.TempDir(), "pg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, now := context.Background(), time.Now()
	for _, e := range []struct{ hook, id string }{{"a", "e1"}, {"a", "e2"}, {"a", "e3"}, {"b", "e1"}} {
		_, _ = s.Enqueue(ctx, e.hook, e.id, "key.created", []byte("{}"), now, 10)
	}
	ds, _ := s.Deliveries(ctx, DeliveryFilter{Hook: "a"})
	if len(ds) != 3 || ds[0].EventID != "e3" {
		t.Fatalf("newest first: %+v", ds)
	}
	// a: e1 delivered, e2 given up, e3 failing; b untouched.
	e1, e2, e3 := ds[2], ds[1], ds[0]
	e1.State, e1.Attempts, e1.DoneAt = DeliveryDelivered, 1, now
	e2.State, e2.Attempts, e2.DoneAt, e2.LastError = DeliveryFailed, 10, now, "answered 503"
	e3.Attempts, e3.NextAt, e3.LastError = 2, now.Add(time.Minute), "answered 502"
	for _, d := range []Delivery{e1, e2, e3} {
		if err := s.Finish(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if ds, _ := s.Deliveries(ctx, DeliveryFilter{State: DeliveryFailed}); len(ds) != 1 || ds[0].ID != e2.ID {
		t.Errorf("failed: %+v", ds)
	}
	if ds, _ := s.Deliveries(ctx, DeliveryFilter{BeforeID: e3.ID, Limit: 1}); len(ds) != 1 || ds[0].ID != e2.ID {
		t.Errorf("paging: %+v", ds)
	}
	if _, err := s.Delivery(ctx, 999); !errors.Is(err, ErrNoDelivery) {
		t.Errorf("unknown id: %v", err)
	}

	st, err := s.HookStates(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	a := st["a"]
	if a.Pending != 1 || a.Delivered != 1 || a.Failed != 1 || !a.Failing || a.LastError != "answered 502" || a.Attempts != 2 || a.LastDelivered.IsZero() {
		t.Errorf("a: %+v", a)
	}
	if b := st["b"]; b.Pending != 1 || b.Failing {
		t.Errorf("b: %+v", b)
	}
	if st, _ := s.HookStates(ctx, now.Add(time.Hour)); st["a"].Delivered != 0 {
		t.Errorf("since: finished deliveries before it don't count: %+v", st["a"])
	}

	// Every failed delivery of a, then one by id; pending ones stay.
	if n, err := s.Redeliver(ctx, "a", nil, now); n != 1 || err != nil {
		t.Errorf("redeliver failed of a: %d %v", n, err)
	}
	got, _ := s.Delivery(ctx, e2.ID)
	if got.State != DeliveryPending || got.Attempts != 0 || got.LastError != "" {
		t.Errorf("redelivered: %+v", got)
	}
	if n, _ := s.Redeliver(ctx, "", []int64{e1.ID, e3.ID, 999}, now); n != 1 {
		t.Errorf("by id: %d (e3 is still pending, 999 doesn't exist)", n)
	}
	if _, err := s.Redeliver(ctx, "", nil, now); err == nil {
		t.Error("nothing named: no error")
	}
}
