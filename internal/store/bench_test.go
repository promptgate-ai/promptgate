// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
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

// BenchmarkSeriesThirtyDays: a month of per-minute stats with 20 active
// combinations every minute (864,000 rollup rows), folded into hours —
// why charts over days read the daily table instead.
func BenchmarkSeriesThirtyDays(b *testing.B) {
	path := filepath.Join(b.TempDir(), "series.db")
	w, err := Open(path, Options{})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	first := now.Add(-30*24*time.Hour).Unix() / 60
	tx, _ := w.db.Begin()
	ins, _ := tx.Prepare(`INSERT INTO rollups (minute, provider, model, key_name, endpoint, requests, errors,
		input_tokens, output_tokens, cache_tokens, cost_usd, unpriced, dur_hist, ttfb_hist) VALUES (?, 'p', ?, 'k', '', 3, 0, 10, 5, 0, 0.01, 0, x'', x'')`)
	for m := first; m <= now.Unix()/60; m++ {
		for c := 0; c < 20; c++ {
			if _, err := ins.Exec(m, strconv.Itoa(c)); err != nil {
				b.Fatal(err)
			}
		}
	}
	_ = tx.Commit()
	_ = w.Close()
	r, err := OpenReader(path)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	for b.Loop() {
		pts, err := r.Series(context.Background(), now.Add(-30*24*time.Hour), now, time.Hour)
		if err != nil || len(pts) < 720 || pts[1].Requests != 3*20*60 {
			b.Fatalf("%d points, %+v, %v", len(pts), pts[1], err)
		}
	}
}

// BenchmarkWriterBodies: rows/s and file size with logging.bodies on —
// stored as sent, and compressed + sealed. 16 KB requests and 4 KB
// answers of varied code-like JSON.
func BenchmarkWriterBodies(b *testing.B) {
	req, resp := codeJSON(16<<10, 1), codeJSON(4<<10, 2)
	key := make([]byte, 32)
	sealer, _ := secretbox.New(key)
	for name, s := range map[string]Sealer{"plain": nil, "sealed": sealer} {
		b.Run(name, func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "bench.db")
			w, err := Open(path, Options{QueueSize: 1 << 20, Sealer: s})
			if err != nil {
				b.Fatal(err)
			}
			start := time.Now()
			for range b.N {
				e := ev("openai", "gpt-4o-mini", 200, time.Millisecond, 12, 20)
				e.Extra = &event.Extra{RequestBody: req, ResponseBody: resp}
				w.Observe(e)
			}
			if err := w.Close(); err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(w.Written())/time.Since(start).Seconds(), "rows/s")
			b.ReportMetric(float64(w.Dropped()), "dropped")
			if st, err := os.Stat(path); err == nil {
				b.ReportMetric(float64(st.Size())/float64(b.N), "B/row")
			}
		})
	}
}

// codeJSON is a chat request of about n bytes whose content varies like
// source code does.
func codeJSON(n, seed int) []byte {
	var sb strings.Builder
	sb.WriteString(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"`)
	for i := seed; sb.Len() < n; i++ {
		fmt.Fprintf(&sb, `func handler%d(w http.ResponseWriter, r *http.Request) {\n\tid%d := r.PathValue(\"id\") // %x\n\tif n := len(id%d); n > %d { http.Error(w, \"too long: \" + strconv.Itoa(n), %d) }\n}\n`,
			i*7919%100003, i, i*2654435761, i, i%97, 400+i%30)
	}
	sb.WriteString(`"}]}`)
	return []byte(sb.String())
}
