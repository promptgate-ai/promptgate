// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// logRequests writes requests into the harness's request log.
func (h *harness) logRequests(events ...event.Event) {
	h.t.Helper()
	w, err := store.Open(h.db, store.Options{Cost: func(e event.Event) (float64, bool) {
		return float64(e.Usage().Total()) / 1000, true
	}})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, e := range events {
		w.Observe(e)
	}
	if _, err := w.RecordAnomaly(store.Anomaly{Bucket: h.now.Add(-10 * time.Minute), Endpoint: "ticket", Signal: "latency_p95",
		Value: 2.5, Median: 0.4, Threshold: 1, Requests: 30}); err != nil {
		h.t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		h.t.Fatal(err)
	}
}

func request(at time.Time, model, key string, status int, tokens string) event.Event {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":` + tokens + `,"completion_tokens":0}}`))
	return event.Event{Time: at, Route: "/v1/chat/completions", Provider: "openai", Preset: "openai", Model: model,
		Key: key, Status: status, Duration: 80 * time.Millisecond, TTFB: 20 * time.Millisecond, Tap: tap}
}

func TestDashboardEmpty(t *testing.T) {
	h := newHarness(t, "")
	res, body := h.do("GET", "/", h.signIn("admin", testPassword), nil)
	if res.StatusCode != 200 {
		t.Fatalf("%d", res.StatusCode)
	}
	for _, want := range []string{"No requests yet", "OPENAI_BASE_URL=http://127.0.0.1:7878/v1", "No budgets", "All quiet",
		"Nothing yet today", `<svg class="chart"`, "Up for", "1 h 30 min", `data-refresh="30"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestDashboardShowsTraffic(t *testing.T) {
	h := newHarness(t, "")
	cfg := config.Default()
	cfg.Budgets.Total = config.Budget{DailyUSD: 1}
	cfg.Budgets.Keys = map[string]config.Budget{"shop": {DailyTokens: 1000}}
	h.setConfig(cfg)
	// Midday mid-month, so "today" holds the last minutes and "yesterday"
	// is in the same month whatever the clock says.
	y, m, _ := time.Now().UTC().Date()
	h.now = time.Date(y, m, 15, 12, 0, 0, 0, time.UTC)
	now := h.now
	h.logRequests(
		request(now.Add(-time.Minute), "gpt-a", "shop", 200, "500"),
		request(now.Add(-2*time.Minute), "gpt-a", "shop", 200, "400"),
		request(now.Add(-3*time.Minute), "gpt-b", "", 502, "0"),
		request(now.Add(-26*time.Hour), "gpt-a", "shop", 200, "100"), // yesterday
	)
	_, body := h.do("GET", "/", h.signIn("admin", testPassword), nil)
	for _, want := range []string{
		`<div class="num kpi-value">3</div>`, // requests today
		"33%", "1 failed",                    // error rate
		"$0.90", // spend today: 900 tokens
		"gpt-a", "gpt-b", "shop", "(none)",
		"total", "daily_usd", "$0.90 of $1.00", `class="fill warn"`, // 90 % of the budget
		"900 of 1,000",
		"ticket", "latency_p95",
		"<title>", " requests, ", " failed · ",
		"$1.00 this month", // today and yesterday, from the per-day totals
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(body, "No requests yet") {
		t.Error("not empty any more")
	}
	if m := cspViolation.FindString(body); m != "" {
		t.Errorf("%q breaks the CSP", m)
	}
}
