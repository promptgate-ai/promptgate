// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

func TestSeries(t *testing.T) {
	now := time.Now().Truncate(time.Hour).Add(30 * time.Minute)
	at := func(e event.Event, ago time.Duration) event.Event { e.Time = now.Add(-ago); return e }
	cost := func(event.Event) (float64, bool) { return 0.5, true }
	path := fill(t, Options{Cost: cost},
		at(ev("openai", "m", 200, time.Millisecond, 10, 5), 0),
		at(ev("openai", "m", 500, time.Millisecond, 0, 0), 10*time.Minute),
		at(ev("groq", "m", 200, time.Millisecond, 1, 1), 2*time.Hour),
		at(ev("groq", "m", 200, time.Millisecond, 1, 1), 30*time.Hour), // before the window
	)
	r := reader(t, path)
	pts, err := r.Series(t.Context(), now.Add(-24*time.Hour), now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 25 {
		t.Fatalf("%d points", len(pts))
	}
	last, twoAgo := pts[24], pts[22]
	if last.Requests != 2 || last.Errors != 1 || last.Tokens != 15 || last.CostUSD != 1 || !last.Start.Equal(now.Truncate(time.Hour)) {
		t.Errorf("last hour %+v", last)
	}
	if twoAgo.Requests != 1 || pts[23].Requests != 0 || !pts[23].Start.Equal(now.Truncate(time.Hour).Add(-time.Hour)) {
		t.Errorf("gaps must be kept: %+v %+v", twoAgo, pts[23])
	}
	var total int64
	for _, p := range pts {
		total += p.Requests
	}
	if total != 3 {
		t.Errorf("total %d", total)
	}
	if _, err := r.Series(t.Context(), now, now, 90*time.Second); err == nil {
		t.Error("width must be whole minutes")
	}
	if pts, _ := r.Series(t.Context(), now, now.Add(-time.Hour), time.Hour); pts != nil {
		t.Error("an empty range has no points")
	}
}

func TestDaily(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	// 23:30 UTC is already the next day in Berlin.
	late := time.Date(2026, 10, 19, 23, 30, 0, 0, time.UTC)
	at := func(e event.Event, t time.Time) event.Event { e.Time = t; return e }
	cost := func(event.Event) (float64, bool) { return 0.25, true }
	path := fill(t, Options{Cost: cost, Location: berlin},
		at(ev("openai", "a", 200, time.Millisecond, 10, 5), late),
		at(ev("openai", "a", 500, time.Millisecond, 0, 0), late.Add(-2*time.Hour)),
		at(ev("groq", "b", 200, time.Millisecond, 1, 1), late.Add(-2*time.Hour)),
	)
	r := reader(t, path)
	pts, err := r.Daily(t.Context(), "2026-10-01", "2026-10-31")
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].Day != "2026-10-19" || pts[0].Requests != 2 || pts[0].Errors != 1 || pts[0].CostUSD != 0.5 ||
		pts[1].Day != "2026-10-20" || pts[1].Tokens != 15 {
		t.Errorf("days in Berlin: %+v", pts)
	}
	if pts, _ := r.Daily(t.Context(), "2026-10-20", "2026-10-20"); len(pts) != 1 {
		t.Errorf("one day: %+v", pts)
	}
}

func TestDailyBackfillsFromRollups(t *testing.T) {
	// A log written before v12 has rollups but no daily rows.
	path := fill(t, Options{}, ev("openai", "a", 200, time.Millisecond, 10, 5))
	w, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.db.Exec(`DROP TABLE daily; DROP TABLE mcp_rollups; DROP TABLE api_rollups; DROP TABLE oauth_tokens; DROP TABLE oauth_pending; ALTER TABLE requests DROP COLUMN surface;
		DROP TABLE audit; DROP TABLE webhook_deliveries; DROP INDEX requests_plain; DROP TABLE oauth_leases; DROP TABLE mcp_pins; ALTER TABLE requests DROP COLUMN sealed; CREATE TABLE ui_audit (id INTEGER PRIMARY KEY, ts INTEGER NOT NULL, user TEXT NOT NULL,
		action TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', ip TEXT NOT NULL DEFAULT ''); PRAGMA user_version = 11`)
	_ = w.Close()
	w, err = Open(path, Options{}) // migrates again
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	today := time.Now().UTC().Format(time.DateOnly)
	pts, err := reader(t, path).Daily(t.Context(), today, today)
	if err != nil || len(pts) != 1 || pts[0].Requests != 1 || pts[0].Tokens != 15 {
		t.Errorf("backfill: %+v %v", pts, err)
	}
}

func TestDailyBy(t *testing.T) {
	now := time.Now()
	cost := func(event.Event) (float64, bool) { return 0.5, true }
	a := ev("openai", "gpt-a", 200, time.Millisecond, 10, 5)
	a.Key, a.User, a.Time = "shop", "alice", now
	b := ev("groq", "llama", 500, time.Millisecond, 1, 1)
	b.Key, b.Time = "ops", now
	old := ev("openai", "gpt-a", 200, time.Millisecond, 1, 1)
	old.Key, old.User, old.Time = "shop", "alice", now.AddDate(0, 0, -3)
	r := reader(t, fill(t, Options{Cost: cost}, a, b, old))
	today, first := Day(now, time.UTC), Day(now.AddDate(0, 0, -7), time.UTC)

	byModel, err := r.DailyBy(t.Context(), first, today, "model")
	if err != nil || len(byModel) != 3 || byModel[0].Day != Day(old.Time, time.UTC) {
		t.Fatalf("%+v %v", byModel, err)
	}
	var gptToday DayGroup
	for _, g := range byModel {
		if g.Day == today && g.Group == "gpt-a" {
			gptToday = g
		}
	}
	if gptToday.Requests != 1 || gptToday.Input != 10 || gptToday.Output != 5 || gptToday.CostUSD != 0.5 {
		t.Errorf("gpt-a today: %+v", gptToday)
	}
	users, _ := r.DailyBy(t.Context(), today, today, "user")
	if len(users) != 1 || users[0].Group != "alice" || users[0].Key != "shop" {
		t.Errorf("users: %+v", users)
	}
	total, _ := r.DailyBy(t.Context(), today, today, "")
	if len(total) != 1 || total[0].Requests != 2 || total[0].Errors != 1 {
		t.Errorf("total: %+v", total)
	}
	if _, err := r.DailyBy(t.Context(), first, today, "status"); err == nil {
		t.Error("unknown grouping must fail")
	}
	last, err := r.LastDays(t.Context())
	if err != nil || last["shop"] != today || last["ops"] != today || len(last) != 2 {
		t.Errorf("last days %v %v", last, err)
	}
}

func TestUnpriced(t *testing.T) {
	cost := func(e event.Event) (float64, bool) { return 1, e.Model == "priced" }
	r := reader(t, fill(t, Options{Cost: cost},
		ev("openai", "priced", 200, time.Millisecond, 1, 1),
		ev("groq", "mystery", 200, time.Millisecond, 1, 1),
		ev("groq", "mystery", 200, time.Millisecond, 1, 1),
		ev("groq", "mystery", 500, time.Millisecond, 0, 0), // failed: not unpriced
	))
	today := Day(time.Now(), time.UTC)
	got, err := r.Unpriced(t.Context(), today, today)
	if err != nil || len(got) != 1 || got[0].Key != "groq" || got[0].Group != "mystery" || got[0].Unpriced != 2 {
		t.Errorf("%+v %v", got, err)
	}
}
