// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"strconv"
	"testing"
	"time"
)

// clock is a settable time source for the bus.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTestBus() (*Bus, *clock, *Subscription) {
	c := &clock{t: time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)}
	b := New()
	b.now = c.now
	return b, c, b.Subscribe("test", 100, nil)
}

func drain(s *Subscription) []Event {
	var out []Event
	for {
		select {
		case e := <-s.Events():
			out = append(out, e)
		default:
			return out
		}
	}
}

func TestOnceFiresOncePerPeriod(t *testing.T) {
	b, c, s := newTestBus()
	end := c.t.Add(12 * time.Hour)
	for range 5 {
		b.Once("budget|key|ci|"+strconv.FormatInt(end.Unix(), 10), end, BudgetExceeded, nil)
	}
	if n := len(drain(s)); n != 1 {
		t.Fatalf("got %d events, want 1", n)
	}
	c.t = end // the next period has its own key, and the old one has expired too
	if !b.Once("budget|key|ci|"+strconv.FormatInt(end.Unix(), 10), end.Add(24*time.Hour), BudgetExceeded, nil) {
		t.Fatal("expired key did not fire")
	}
}

func TestThrottleCountsRepeats(t *testing.T) {
	b, c, s := newTestBus()
	for range 4 {
		b.Throttle("k", time.Minute, LimitExceeded, map[string]any{"scope": "key"})
	}
	got := drain(s)
	if len(got) != 1 || got[0].Data["repeated"] != nil {
		t.Fatalf("first window: %+v", got)
	}
	c.t = c.t.Add(time.Minute)
	b.Throttle("k", time.Minute, LimitExceeded, nil)
	got = drain(s)
	if len(got) != 1 || got[0].Data["repeated"] != 3 {
		t.Fatalf("second window: %+v", got)
	}
	b.Throttle("other", time.Minute, LimitExceeded, nil) // keys are independent
	if len(drain(s)) != 1 {
		t.Fatal("another key was throttled")
	}
}

func TestGateSweeps(t *testing.T) {
	b, c, _ := newTestBus()
	for i := range sweepAt {
		b.Throttle(strconv.Itoa(i), time.Minute, LimitExceeded, nil)
	}
	b.Throttle("0", time.Minute, LimitExceeded, nil) // held back: kept a while for its count
	c.t = c.t.Add(2 * time.Minute)
	b.Throttle("new", time.Minute, LimitExceeded, nil)
	if n := len(b.gate.m); n != 2 {
		t.Fatalf("after sweep %d marks, want 2 (the held-back one and the new one)", n)
	}
	c.t = c.t.Add(2 * time.Hour)
	b.gate.sweep(c.t)
	if n := len(b.gate.m); n != 0 {
		t.Fatalf("stale marks kept: %d", n)
	}
}
