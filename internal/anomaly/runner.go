// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anomaly

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// baselineSpan is how far back a baseline reaches.
const baselineSpan = 7 * 24 * time.Hour

// Runner checks every endpoint after each window and records what it
// finds in the request log.
type Runner struct {
	Reader *store.Reader
	Writer *store.Writer
	Rules  Rules
	Log    *slog.Logger
	// Events hears of anomalies as they start and end; may be nil.
	Events *ops.Bus

	mu     sync.Mutex
	active [][2]string // endpoint, signal of the last check
}

// Check judges the last complete window of every endpoint.
func (r *Runner) Check(ctx context.Context, now time.Time) error {
	current := now.Truncate(Width).Add(-Width)
	all, err := r.Reader.EndpointBuckets(ctx, current.Add(-baselineSpan), Width)
	if err != nil {
		return err
	}
	var active [][2]string
	for endpoint, buckets := range all {
		var cur *Bucket
		var history []Bucket
		for _, b := range buckets {
			ab := Bucket{Start: b.Start, Requests: b.Requests, Errors: b.Errors, Successes: b.Successes,
				CostUSD: b.CostUSD, P95: b.P95}
			switch {
			case b.Start.Equal(current):
				cur = &ab
			case b.Start.Before(current):
				history = append(history, ab)
			}
		}
		if cur == nil {
			continue
		}
		for _, f := range Detect(endpoint, *cur, history, r.Rules) {
			active = append(active, [2]string{f.Endpoint, f.Signal})
			isNew, err := r.Writer.RecordAnomaly(store.Anomaly{Bucket: f.Bucket, Endpoint: f.Endpoint, Signal: f.Signal,
				Value: f.Value, Median: f.Median, Threshold: f.Threshold, Requests: f.Requests})
			if err != nil {
				return err
			}
			if isNew {
				r.Events.Publish(ops.AnomalyDetected, map[string]any{"endpoint": f.Endpoint, "signal": f.Signal,
					"value": round(f.Value), "usual": round(f.Median), "threshold": round(f.Threshold),
					"requests": f.Requests, "window": f.Bucket.UTC().Format(time.RFC3339)})
				r.Log.Warn("endpoint anomaly", "endpoint", f.Endpoint, "signal", f.Signal, "value", round(f.Value),
					"usual", round(f.Median), "threshold", round(f.Threshold), "window", f.Bucket.Format("15:04"))
			}
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i][0]+active[i][1] < active[j][0]+active[j][1] })
	r.mu.Lock()
	before := r.active
	r.active = active
	r.mu.Unlock()
	for _, a := range before {
		if !slices.Contains(active, a) {
			r.Events.Publish(ops.AnomalyResolved, map[string]any{"endpoint": a[0], "signal": a[1]})
		}
	}
	return nil
}

// Active lists the endpoint/signal pairs anomalous in the last check.
func (r *Runner) Active() [][2]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active
}

// Run checks once now and then after every window until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	next := func() time.Duration { // a few seconds into the next window: its stats are written
		now := time.Now()
		return now.Truncate(Width).Add(Width + 5*time.Second).Sub(now)
	}
	if err := r.Check(ctx, time.Now()); err != nil {
		r.Log.Error("anomaly check failed", "err", err)
	}
	t := time.NewTimer(next())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := r.Check(ctx, time.Now()); err != nil && ctx.Err() == nil {
				r.Log.Error("anomaly check failed", "err", err)
			}
			t.Reset(next())
		}
	}
}

func round(v float64) float64 { return float64(int64(v*10000+0.5)) / 10000 }
