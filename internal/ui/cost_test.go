// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestCostSpan(t *testing.T) {
	now := time.Date(2026, 1, 20, 15, 0, 0, 0, time.UTC)
	d := func(t time.Time) string { return t.Format(time.DateOnly) }
	for key, want := range map[string][4]string{
		"7d":        {"2026-01-14", "2026-01-20", "2026-01-07", "2026-01-13"},
		"30d":       {"2025-12-22", "2026-01-20", "2025-11-22", "2025-12-21"},
		"month":     {"2026-01-01", "2026-01-20", "2025-12-01", "2025-12-20"},
		"lastmonth": {"2025-12-01", "2025-12-31", "2025-11-01", "2025-11-30"},
	} {
		cur, prev := costSpan(key, now)
		if got := [4]string{d(cur.first), d(cur.last), d(prev.first), d(prev.last)}; got != want {
			t.Errorf("%s: %v, want %v", key, got, want)
		}
	}
	if cur, _ := costSpan("90d", now); cur.days() != 90 {
		t.Errorf("90d spans %d days", cur.days())
	}
}

func TestCostPage(t *testing.T) {
	h := newHarness(t, "")
	cfg := config.Default()
	cfg.Budgets.Keys = map[string]config.Budget{"shop": {MonthlyUSD: 10}}
	h.setConfig(cfg)
	y, m, _ := time.Now().UTC().Date()
	h.now = time.Date(y, m, 15, 12, 0, 0, 0, time.UTC)
	a := request(h.now.Add(-time.Hour), "gpt-a", "shop", 200, "3000")
	a.User = "alice"
	b := request(h.now.Add(-2*time.Hour), "=cmd|' /C calc'!A0", "ops", 200, "1000")
	old := request(h.now.AddDate(0, 0, -40), "gpt-a", "shop", 200, "500") // the period before "30d"
	h.logRequests(a, b, request(h.now.Add(-3*time.Hour), "gpt-a", "shop", 500, "0"), old)
	c := h.signIn("admin", testPassword)

	res, body := h.do("GET", "/cost", c, nil)
	if res.StatusCode != 200 {
		t.Fatalf("%d", res.StatusCode)
	}
	for _, want := range []string{
		`class="seg active">Last 30 days`, "By model", `class="nav-item active"`,
		"$4.00",     // total: 4000 tokens at $1 per 1000
		"&#43;700%", // vs. $0.50 in the 30 days before
		"gpt-a", "$3.00", "Total",
		"shop", "monthly_usd", ">$10.00<", // budgets
		`href="/cost.csv?by=model&amp;range=30d"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if i, j := strings.Index(body, ">gpt-a<"), strings.Index(body, ">=cmd"); i < 0 || j < 0 || i > j {
		t.Error("rows must be sorted by cost")
	}
	if m := cspViolation.FindString(body); m != "" {
		t.Errorf("%q breaks the CSP", m)
	}
	_, body = h.do("GET", "/cost?by=user&range=7d", c, nil)
	if !strings.Contains(body, ">alice<") || !strings.Contains(body, "key shop") {
		t.Error("by user shows each user with its key")
	}
	_, body = h.do("GET", "/cost?by=nonsense&range=forever", c, nil)
	if !strings.Contains(body, "By model") || !strings.Contains(body, `class="seg active">Last 30 days`) {
		t.Error("unknown choices fall back to the defaults")
	}
}

func TestCostCSV(t *testing.T) {
	h := newHarness(t, "")
	y, m, _ := time.Now().UTC().Date()
	h.now = time.Date(y, m, 15, 12, 0, 0, 0, time.UTC)
	a := request(h.now, "=cmd|' /C calc'!A0", "shop", 200, "1000")
	a.User = "+alice"
	h.logRequests(a)
	c := h.signIn("admin", testPassword)
	if res, _ := h.do("GET", "/cost.csv", nil, nil); res.StatusCode != 303 {
		t.Errorf("signed out: %d", res.StatusCode)
	}
	res, body := h.do("GET", "/cost.csv?by=user&range=7d", c, nil)
	if res.Header.Get("Content-Type") != "text/csv; charset=utf-8" || !strings.Contains(res.Header.Get("Content-Disposition"), `filename="promptgate-cost-user-`) {
		t.Errorf("headers %v", res.Header)
	}
	recs, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(recs) != 2 {
		t.Fatalf("%v %v", recs, err)
	}
	if strings.Join(recs[0], ",") != "day,user,key,requests,errors,input_tokens,output_tokens,cache_tokens,unpriced,cost_usd" {
		t.Errorf("header %v", recs[0])
	}
	if recs[1][1] != "'+alice" || recs[1][9] != "1.000000" {
		t.Errorf("row %v", recs[1])
	}
	_, body = h.do("GET", "/cost.csv?by=model&range=7d", c, nil)
	if !strings.Contains(body, ",'=cmd|") {
		t.Errorf("a formula must be defused: %s", body)
	}
}
