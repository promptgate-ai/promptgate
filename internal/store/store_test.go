// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func ev(provider, model string, status int, dur time.Duration, in, out int64) event.Event {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":` + strconv.FormatInt(in, 10) +
		`,"completion_tokens":` + strconv.FormatInt(out, 10) + `}}`))
	return event.Event{Time: time.Now(), Route: "/v1/chat/completions", Provider: provider, Preset: provider,
		Model: model, Status: status, Duration: dur, TTFB: dur / 2, Bytes: 100, Tap: tap}
}

func fill(t *testing.T, opts Options, events ...event.Event) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", "promptgate.db")
	w, err := Open(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		w.Observe(e)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if w.Written() != int64(len(events)) {
		t.Fatalf("written %d of %d", w.Written(), len(events))
	}
	return path
}

func reader(t *testing.T, path string) *Reader {
	t.Helper()
	r, err := OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestWriteAndRecent(t *testing.T) {
	cost := func(e event.Event) (float64, bool) { return 0.5, e.Model == "priced" }
	fail := ev("anthropic", "claude", 502, 0, 0, 0)
	fail.Err, fail.Key, fail.Stream = errors.New("unreachable"), "team", true
	path := fill(t, Options{BatchSize: 2, Cost: cost},
		ev("openai", "priced", 200, 10*time.Millisecond, 12, 20), ev("openai", "free", 404, time.Millisecond, 0, 0), fail)

	ctx := context.Background()
	all, err := reader(t, path).Recent(ctx, Filter{}, 10)
	if err != nil || len(all) != 3 {
		t.Fatalf("rows=%d err=%v", len(all), err)
	}
	newest, oldest := all[0], all[2]
	if newest.Error != "unreachable" || !newest.Stream || newest.Key != "team" || newest.Cost != nil {
		t.Errorf("newest = %+v", newest)
	}
	if oldest.Input != 12 || oldest.Output != 20 || oldest.Cost == nil || *oldest.Cost != 0.5 || oldest.Duration != 10*time.Millisecond {
		t.Errorf("oldest = %+v", oldest)
	}
	filters := map[string]Filter{
		"provider": {Provider: "anthropic"}, "model": {Model: "free"}, "key": {Key: "team"},
		"class": {Status: "5xx"}, "exact": {Status: "404"}, "since": {Since: time.Now().Add(time.Hour)},
	}
	want := map[string]int{"provider": 1, "model": 1, "key": 1, "class": 1, "exact": 1, "since": 0}
	for name, f := range filters {
		rows, err := reader(t, path).Recent(ctx, f, 10)
		if err != nil || len(rows) != want[name] {
			t.Errorf("%s: rows=%d err=%v", name, len(rows), err)
		}
	}
	follow, _ := reader(t, path).Recent(ctx, Filter{Follow: true, AfterID: oldest.ID}, 10)
	if len(follow) != 2 || follow[0].ID >= follow[1].ID {
		t.Errorf("follow must return newer rows oldest-first: %+v", follow)
	}
	older, _ := reader(t, path).Recent(ctx, Filter{BeforeID: follow[1].ID}, 10)
	if len(older) != 2 || older[0].ID != follow[0].ID || older[1].ID != oldest.ID {
		t.Errorf("paging back must return older rows newest-first: %+v", older)
	}
	if _, err := reader(t, path).Recent(ctx, Filter{Status: "teapot"}, 10); err == nil {
		t.Error("bad status filter must fail")
	}
}

func TestStats(t *testing.T) {
	var events []event.Event
	for i := 1; i <= 100; i++ {
		events = append(events, ev("openai", "gpt", 200, time.Duration(i)*time.Millisecond, 10, 5))
	}
	events = append(events, ev("openai", "gpt", 500, time.Second, 0, 0), ev("groq", "llama", 200, 7*time.Millisecond, 1, 1))
	path := fill(t, Options{Cost: func(e event.Event) (float64, bool) { return 0.01, e.Provider == "openai" }}, events...)

	stats, err := reader(t, path).Stats(context.Background(), time.Time{}, "provider")
	if err != nil || len(stats) != 2 {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
	o, g := stats[0], stats[1]
	if o.Group != "openai" || o.Requests != 101 || o.Errors != 1 || o.Input != 1000 || o.Output != 500 {
		t.Errorf("openai = %+v", o)
	}
	near := func(got, want time.Duration) bool { // histogram precision: ±3.5 %
		d := float64(got - want)
		return d < 0.035*float64(want) && d > -0.035*float64(want)
	}
	if !near(o.P50, 50*time.Millisecond) || !near(o.P95, 95*time.Millisecond) || !near(o.TTFB50, 25*time.Millisecond) {
		t.Errorf("percentiles p50=%v p95=%v ttfb=%v", o.P50, o.P95, o.TTFB50)
	}
	if o.Cost < 1.0099 || o.Cost > 1.0101 || o.Unpriced != 0 {
		t.Errorf("cost=%v unpriced=%d", o.Cost, o.Unpriced)
	}
	if !near(g.P50, 7*time.Millisecond) || g.P95 != g.P50 || g.Unpriced != 1 || g.Cost != 0 {
		t.Errorf("single-row group = %+v", g)
	}
	total, _ := reader(t, path).Stats(context.Background(), time.Time{}, "")
	if len(total) != 1 || total[0].Requests != 102 {
		t.Errorf("total = %+v", total)
	}
	if _, err := reader(t, path).Stats(context.Background(), time.Time{}, "route; DROP TABLE requests"); err == nil {
		t.Error("unknown group must be rejected")
	}
}

func TestRetentionPrunes(t *testing.T) {
	old := ev("openai", "gpt", 200, time.Millisecond, 1, 1)
	old.Time = time.Now().Add(-48 * time.Hour)
	path := fill(t, Options{}, old, ev("openai", "gpt", 200, time.Millisecond, 1, 1))
	w, err := Open(path, Options{Retention: 24 * time.Hour}) // prunes on start
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	rows, _ := reader(t, path).Recent(context.Background(), Filter{}, 10)
	if len(rows) != 1 {
		t.Errorf("rows after prune = %d, want 1", len(rows))
	}
}

func TestQueueOverflowDrops(t *testing.T) {
	var logs bytes.Buffer
	w, err := Open(filepath.Join(t.TempDir(), "x.db"), Options{QueueSize: 1, FlushEvery: time.Hour, BatchSize: 1 << 20,
		Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		w.Observe(ev("openai", "gpt", 200, 0, 0, 0))
	}
	if w.Dropped() == 0 {
		t.Error("a full queue must drop instead of blocking")
	}
	w.Close()
	w.Close() // idempotent
	if !strings.Contains(logs.String(), "request log dropped entries") {
		t.Errorf("drops must be reported: %s", logs.String())
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := OpenReader(filepath.Join(t.TempDir(), "none.db")); !errors.Is(err, ErrNoLog) {
		t.Errorf("err = %v, want ErrNoLog", err)
	}
	path := fill(t, Options{})
	w, _ := Open(path, Options{})
	_, _ = w.db.Exec(`PRAGMA user_version = 99`)
	w.Close()
	if _, err := Open(path, Options{}); err == nil {
		t.Error("a newer schema must be refused")
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(blocker, "sub", "x.db"), Options{}); err == nil {
		t.Error("a file in the parent path must fail")
	}
}

func TestRollupsMergeLateArrivals(t *testing.T) {
	minute := time.Now().Truncate(time.Minute).Add(-10 * time.Minute)
	first := ev("openai", "gpt", 200, 4*time.Millisecond, 10, 1)
	first.Time = minute
	path := fill(t, Options{}, first)

	// A new writer has no memory of that minute; a late request for it
	// (e.g. a long stream) must merge with the stored aggregate.
	late := ev("openai", "gpt", 200, 400*time.Millisecond, 5, 2)
	late.Time = minute.Add(30 * time.Second)
	w, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Observe(late)
	w.Close()

	stats, err := reader(t, path).Stats(context.Background(), minute.Add(-time.Minute), "")
	if err != nil || len(stats) != 1 {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
	if s := stats[0]; s.Requests != 2 || s.Input != 15 || s.Output != 3 || s.P95 < 380*time.Millisecond {
		t.Errorf("late arrival not merged: %+v", s)
	}
	if empty, _ := reader(t, path).Stats(context.Background(), time.Now().Add(time.Hour), ""); len(empty) != 0 {
		t.Errorf("future window must be empty: %+v", empty)
	}
}

func TestStatsRetentionIsSeparate(t *testing.T) {
	old := ev("openai", "gpt", 200, time.Millisecond, 1, 1)
	old.Time = time.Now().Add(-72 * time.Hour)
	path := fill(t, Options{}, old, ev("openai", "gpt", 200, time.Millisecond, 1, 1))
	count := func(opts Options) int64 {
		w, err := Open(path, opts)
		if err != nil {
			t.Fatal(err)
		}
		w.Close()
		stats, _ := reader(t, path).Stats(context.Background(), time.Time{}, "")
		if len(stats) != 1 {
			t.Fatalf("stats = %+v", stats)
		}
		return stats[0].Requests
	}
	// Pruning request rows must not erase the history budgets rely on.
	if n := count(Options{Retention: 24 * time.Hour}); n != 2 {
		t.Errorf("request retention pruned rollups: %d", n)
	}
	if n := count(Options{StatsRetention: 24 * time.Hour}); n != 1 {
		t.Errorf("rollups past stats retention must be pruned: %d", n)
	}
}
