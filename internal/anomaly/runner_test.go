// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anomaly

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// TestRunnerFindsAnomalies writes a calm week and a failing last window
// for one endpoint into a real request log, then checks it.
func TestRunnerFindsAnomalies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "promptgate.db")
	w, err := store.Open(path, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	current := now.Truncate(Width).Add(-Width)
	add := func(at time.Time, endpoint string, status int, dur time.Duration) {
		w.Observe(event.Event{Time: at, Route: "/gw/{endpoint}", Provider: "openai", Model: "m", Extra: &event.Extra{Endpoint: endpoint},
			Status: status, Duration: dur})
	}
	for i := 1; i <= 20; i++ { // 20 calm windows: 10 requests, 0–1 errors, ~200 ms
		start := current.Add(-time.Duration(i) * 30 * time.Minute)
		for j := range 10 {
			status := 200
			if j == 0 && i%2 == 0 {
				status = 500
			}
			add(start.Add(time.Duration(j)*time.Second), "faq", status, 200*time.Millisecond)
		}
	}
	for j := range 10 { // the last window: 6 of 10 fail
		status := 200
		if j < 6 {
			status = 502
		}
		add(current.Add(time.Duration(j)*time.Second), "faq", status, 200*time.Millisecond)
	}
	add(current, "quiet", 500, time.Second) // too few requests to judge
	if err := w.Close(); err != nil {       // writes everything
		t.Fatal(err)
	}
	if w, err = store.Open(path, store.Options{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	r, err := store.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	var logs bytes.Buffer
	bus := ops.New()
	sub := bus.Subscribe("test", 8, nil)
	run := &Runner{Reader: r, Writer: w, Rules: DefaultRules, Log: slog.New(slog.NewTextHandler(&logs, nil)), Events: bus}
	if err := run.Check(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if a := run.Active(); len(a) != 1 || a[0] != [2]string{"faq", ErrorRate} {
		t.Fatalf("active %v", a)
	}
	if !strings.Contains(logs.String(), "endpoint anomaly") || !strings.Contains(logs.String(), "signal=error_rate") {
		t.Errorf("log: %s", logs.String())
	}
	if e := <-sub.Events(); e.Type != ops.AnomalyDetected || e.Data["endpoint"] != "faq" ||
		e.Data["signal"] != ErrorRate || e.Data["value"] != 0.6 || e.Data["requests"] != int64(10) {
		t.Errorf("event %+v", e)
	}
	logs.Reset()
	if err := run.Check(context.Background(), now); err != nil || logs.Len() != 0 || len(sub.Events()) != 0 {
		t.Errorf("a second check records, logs and reports the window once: %v %s", err, logs.String())
	}
	as, err := r.Anomalies(context.Background(), now.Add(-time.Hour))
	if err != nil || len(as) != 1 || as[0].Value != 0.6 || as[0].Requests != 10 || !as[0].Bucket.Equal(current) {
		t.Errorf("recorded %+v %v", as, err)
	}
	// The next window is calm: the anomaly is over.
	if err := run.Check(context.Background(), now.Add(Width)); err != nil {
		t.Fatal(err)
	}
	if e := <-sub.Events(); e.Type != ops.AnomalyResolved || e.Data["endpoint"] != "faq" || e.Data["signal"] != ErrorRate {
		t.Errorf("resolved %+v", e)
	}
}
