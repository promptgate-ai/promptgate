// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPublishFansOut(t *testing.T) {
	b := New()
	all := b.Subscribe("all", 4, nil)
	budgets := b.Subscribe("budgets", 4, func(typ string) bool { return Match("budget.*", typ) })
	b.Publish(BudgetExceeded, map[string]any{"scope": "total"})
	b.Publish(MCPServerDown, nil)
	if got := (<-all.Events()).Type; got != BudgetExceeded {
		t.Fatalf("first = %s", got)
	}
	e := <-all.Events()
	if e.Type != MCPServerDown || e.Data == nil {
		t.Fatalf("second = %+v", e)
	}
	if got := (<-budgets.Events()).Type; got != BudgetExceeded {
		t.Fatalf("budgets got %s", got)
	}
	select {
	case e := <-budgets.Events():
		t.Fatalf("filter let %s through", e.Type)
	default:
	}
	published, _ := b.Stats()
	if published[BudgetExceeded] != 1 || published[MCPServerDown] != 1 {
		t.Fatalf("published = %v", published)
	}
}

func TestPublishNeverBlocks(t *testing.T) {
	b := New()
	s := b.Subscribe("slow", 2, nil)
	done := make(chan struct{})
	go func() {
		for range 10 {
			b.Publish(LogDropped, nil)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked on a full queue")
	}
	if s.Dropped() != 8 {
		t.Fatalf("dropped = %d, want 8", s.Dropped())
	}
	if _, dropped := b.Stats(); dropped["slow"] != 8 {
		t.Fatalf("stats dropped = %v", dropped)
	}
}

func TestNilBus(t *testing.T) {
	var b *Bus
	b.Publish(LogDropped, nil)
	b.Close()
	if b.Once("k", time.Now().Add(time.Hour), LogDropped, nil) || b.Throttle("k", time.Minute, LogDropped, nil) {
		t.Fatal("nil bus fired")
	}
	if b.LimitDenied() != nil || b.ServerHealth("x") != nil || Watch(b) != nil {
		t.Fatal("nil bus returned hooks")
	}
	if p, d := b.Stats(); len(p)+len(d) != 0 || b.Subscribers() != nil {
		t.Fatal("nil bus has stats")
	}
}

func TestCloseAndUnsubscribe(t *testing.T) {
	b := New()
	a, c := b.Subscribe("a", 1, nil), b.Subscribe("c", 1, nil)
	if got := strings.Join(b.Subscribers(), ","); got != "a,c" {
		t.Fatalf("subscribers = %s", got)
	}
	b.Unsubscribe(a)
	if _, open := <-a.Events(); open {
		t.Fatal("unsubscribed queue still open")
	}
	b.Close()
	b.Close() // twice is fine
	if _, open := <-c.Events(); open {
		t.Fatal("queue open after Close")
	}
	b.Publish(LogDropped, nil) // after Close: dropped, no panic
	late := b.Subscribe("late", 1, nil)
	if _, open := <-late.Events(); open {
		t.Fatal("subscription after Close is open")
	}
}

func TestConcurrentPublish(t *testing.T) {
	b := New()
	s := b.Subscribe("all", 1000, nil)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 50 {
				b.Publish(LimitExceeded, map[string]any{"n": 1})
			}
		})
	}
	wg.Wait()
	b.Close()
	n := 0
	for range s.Events() {
		n++
	}
	if n != 500 {
		t.Fatalf("got %d events, want 500", n)
	}
}

func TestEventJSON(t *testing.T) {
	b := New()
	b.now = func() time.Time { return time.Date(2026, 10, 23, 12, 0, 0, 0, time.FixedZone("x", 3600)) }
	s := b.Subscribe("all", 1, nil)
	b.Publish(BudgetWarning, map[string]any{"scope": "key", "name": "ci"})
	raw, err := json.Marshal(<-s.Events())
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	if got["type"] != BudgetWarning || got["timestamp"] != "2026-10-23T11:00:00Z" ||
		!strings.HasPrefix(got["id"].(string), "evt_") || got["data"].(map[string]any)["name"] != "ci" {
		t.Fatalf("json = %s", raw)
	}
}

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for range 1000 {
		id := NewID()
		if len(id) != 30 || !strings.HasPrefix(id, "evt_") || seen[id] {
			t.Fatalf("bad or duplicate id %q", id)
		}
		if id[4:13] < prev { // the first 45 bits are time: they sort
			t.Fatalf("ids out of order: %s after %s", id, prev)
		}
		seen[id], prev = true, id[4:13]
	}
}
