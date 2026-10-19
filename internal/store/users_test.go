// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

func userEv(at time.Time, key, user, model string, status int, in int64) event.Event {
	e := ev("openai", model, status, time.Millisecond, in, 1)
	e.Time, e.Key, e.User = at, key, user
	return e
}

func TestUserColumnAndDailyTotals(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	cost := func(e event.Event) (float64, bool) { return 0.25, e.Model == "priced" }
	now := time.Now()
	// 23:30 UTC on 1 Oct is 01:30 on 2 Oct in Berlin: the budget day counts.
	late := time.Date(2026, 10, 1, 23, 30, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "promptgate.db")
	write := func(events ...event.Event) {
		w, err := Open(path, Options{Cost: cost, Location: berlin})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			w.Observe(e)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write(userEv(now, "shop", "alice", "priced", 200, 10), userEv(now, "shop", "alice", "priced", 200, 5),
		userEv(now, "shop", "bob", "free", 200, 7), userEv(now, "app", "alice", "priced", 500, 3),
		userEv(now, "shop", "", "priced", 200, 99), userEv(late, "shop", "carol", "priced", 200, 1))
	write(userEv(now, "shop", "alice", "priced", 429, 0)) // a second writer adds to the same day

	r := reader(t, path)
	ctx := context.Background()
	rows, err := r.Recent(ctx, Filter{User: "alice", Key: "shop"}, 10)
	if err != nil || len(rows) != 3 || rows[0].User != "alice" {
		t.Fatalf("filter: %+v %v", rows, err)
	}
	stats, err := r.UserStats(ctx, now.Add(-time.Hour), berlin, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []Stat{
		{Group: "alice", Key: "shop", Requests: 3, Errors: 1, Input: 15, Output: 3, Cost: 0.75},
		{Group: "alice", Key: "app", Requests: 1, Errors: 1, Input: 3, Output: 1, Cost: 0.25},
		{Group: "bob", Key: "shop", Requests: 1, Input: 7, Output: 1, Unpriced: 1},
	}
	if len(stats) != len(want) {
		t.Fatalf("stats %+v", stats)
	}
	for i := range want {
		if stats[i] != want[i] {
			t.Errorf("stats[%d] = %+v, want %+v", i, stats[i], want[i])
		}
	}
	if s, _ := r.UserStats(ctx, now.Add(-time.Hour), berlin, "app", 0); len(s) != 1 || s[0].Key != "app" {
		t.Errorf("key filter: %+v", s)
	}
	if s, _ := r.UserStats(ctx, now.Add(-time.Hour), berlin, "", 1); len(s) != 1 || s[0].Group != "alice" {
		t.Errorf("top: %+v", s)
	}
	if s, _ := r.UserStats(ctx, late, berlin, "", 0); len(s) != 4 || s[2].Group != "carol" || s[2].Cost != 0.25 {
		t.Errorf("berlin day: %+v", s)
	}
	if Day(late, berlin) != "2026-10-02" || Day(late, time.UTC) != "2026-10-01" {
		t.Error("Day must use the location")
	}
}

func TestUserDailyPrunedWithStats(t *testing.T) {
	old := time.Now().Add(-72 * time.Hour)
	path := fill(t, Options{}, userEv(old, "k", "u", "m", 200, 1), userEv(time.Now(), "k", "v", "m", 200, 1))
	w, err := Open(path, Options{StatsRetention: 24 * time.Hour}) // prunes on start
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	s, err := reader(t, path).UserStats(context.Background(), old, time.UTC, "", 0)
	if err != nil || len(s) != 1 || s[0].Group != "v" {
		t.Errorf("after prune: %+v %v", s, err)
	}
}

func TestUserSpending(t *testing.T) {
	cost := func(event.Event) (float64, bool) { return 0.5, true }
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	events := []event.Event{userEv(now, "shop", "alice", "m", 200, 10), userEv(now, "", "alice", "m", 200, 3)}
	if dayStart.After(monthStart) { // earlier this month, not today
		events = append(events, userEv(dayStart.Add(-time.Hour), "shop", "alice", "m", 200, 20))
	}
	path := fill(t, Options{Cost: cost}, events...)
	got, err := reader(t, path).UserSpending(context.Background(), dayStart, monthStart, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	a := got[[2]string{"shop", "alice"}]
	if a.DayTokens != 11 || a.DayUSD != 0.5 || got[[2]string{"", "alice"}].DayTokens != 4 {
		t.Errorf("spending %+v", got)
	}
	if want := int64(11) + map[bool]int64{true: 21}[dayStart.After(monthStart)]; a.MonthTokens != want {
		t.Errorf("month tokens %d, want %d", a.MonthTokens, want)
	}
}
