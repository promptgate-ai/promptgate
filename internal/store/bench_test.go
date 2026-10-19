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

// BenchmarkWriterThroughput measures sustained rows/s through the queue,
// usage parsing, pricing and batched inserts — without end users, and
// with 10,000 of them (every row also updates user_daily).
func BenchmarkWriterThroughput(b *testing.B) {
	b.Run("no-users", func(b *testing.B) { writerThroughput(b, 0) })
	b.Run("10k-users", func(b *testing.B) { writerThroughput(b, 10000) })
}

func writerThroughput(b *testing.B, users int) {
	w, err := Open(filepath.Join(b.TempDir(), "bench.db"), Options{
		QueueSize: 1 << 20,
		Cost:      func(e event.Event) (float64, bool) { u := e.Usage(); return float64(u.Total()) * 1e-6, true },
	})
	if err != nil {
		b.Fatal(err)
	}
	events := make([]event.Event, b.N)
	for i := range events {
		events[i] = ev("openai", "gpt-4o-mini", 200, time.Millisecond, 12, 20) // fresh tap each
		if users > 0 {
			events[i].User = "user-" + strconv.Itoa(i%users)
		}
	}
	b.ResetTimer()
	start := time.Now()
	for i := range events {
		w.Observe(events[i])
	}
	if err := w.Close(); err != nil { // waits until every row is committed
		b.Fatal(err)
	}
	b.ReportMetric(float64(w.Written())/time.Since(start).Seconds(), "rows/s")
	b.ReportMetric(float64(w.Dropped()), "dropped")
}

// BenchmarkStatsOneMillion: stats over a day holding one million requests
// across 3 providers and 4 models — read time must not depend on volume.
func BenchmarkStatsOneMillion(b *testing.B) {
	path := filepath.Join(b.TempDir(), "stats.db")
	w, err := Open(path, Options{QueueSize: 1 << 20})
	if err != nil {
		b.Fatal(err)
	}
	start := time.Now().Add(-24 * time.Hour)
	providers, models := []string{"openai", "anthropic", "groq"}, []string{"a", "b", "c", "d"}
	for i := 0; i < 1_000_000; i++ {
		e := ev(providers[i%3], models[i%4], 200, time.Duration(i%5000)*time.Microsecond, 10, 5)
		e.Time = start.Add(time.Duration(i) * 86 * time.Millisecond) // spread over 24h
		w.Observe(e)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
	r, err := OpenReader(path)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	b.ResetTimer()
	for b.Loop() {
		stats, err := r.Stats(context.Background(), start, "model")
		if err != nil || len(stats) != 4 || stats[0].Requests != 250_000 {
			b.Fatalf("stats = %+v, %v", stats, err)
		}
	}
}
