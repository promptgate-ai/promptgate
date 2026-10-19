// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

var berlin, _ = time.LoadLocation("Europe/Berlin")

// req is a finished request with in+out tokens; price is USD per token.
func req(at time.Time, key, provider string, tokens int64) event.Event {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":` + strconv.FormatInt(tokens, 10) + `,"completion_tokens":0}}`))
	return event.Event{Time: at, Key: key, Provider: provider, Tap: tap}
}

func newTracker(t *testing.T) *Tracker {
	tr := New(berlin, func(e event.Event) (float64, bool) {
		return float64(e.Usage().Total()) / 100, e.Provider != "free"
	})
	t.Cleanup(tr.Close)
	return tr
}

func TestChargeAndSpent(t *testing.T) {
	tr := newTracker(t)
	now := time.Now()
	tr.Observe(req(now, "ci", "openai", 100))
	tr.Observe(req(now, "", "openai", 50))        // passthrough: provider + total only
	tr.Observe(req(now, "ci", "free", 10))        // unpriced: tokens count, USD doesn't
	tr.Observe(event.Event{Time: now, Key: "ci"}) // refused before upstream
	tr.Flush()
	if s := tr.Spent(ScopeKey, "ci", now); s.DayTokens != 110 || s.MonthTokens != 110 || s.DayUSD != 1 {
		t.Errorf("ci = %+v", s)
	}
	if s := tr.Spent(ScopeProvider, "openai", now); s.DayTokens != 150 || s.MonthUSD != 1.5 {
		t.Errorf("openai = %+v", s)
	}
	if s := tr.Spent(ScopeTotal, "", now); s.DayTokens != 160 {
		t.Errorf("total = %+v", s)
	}
	if s := tr.Spent(ScopeKey, "nobody", now); s != (Spend{}) {
		t.Errorf("unknown = %+v", s)
	}
}

func TestPeriodsRollOver(t *testing.T) {
	tr := newTracker(t)
	// 23:30 Berlin on the last day of a month.
	late := time.Date(2026, 10, 31, 23, 30, 0, 0, berlin)
	tr.charge(req(late, "ci", "openai", 100))
	if s := tr.Spent(ScopeKey, "ci", late.Add(time.Hour)); s != (Spend{}) {
		t.Errorf("new day and month must start empty: %+v", s)
	}
	// Mid-month: the day resets, the month keeps counting.
	d1 := time.Date(2026, 11, 10, 12, 0, 0, 0, berlin)
	tr.charge(req(d1, "ci", "openai", 100))
	tr.charge(req(d1.AddDate(0, 0, 1), "ci", "openai", 30))
	if s := tr.Spent(ScopeKey, "ci", d1.AddDate(0, 0, 1)); s.DayTokens != 30 || s.MonthTokens != 130 {
		t.Errorf("next day = %+v", s)
	}
	// A long request from yesterday finishing today counts for the month only.
	tr.charge(req(d1, "ci", "openai", 5))
	if s := tr.Spent(ScopeKey, "ci", d1.AddDate(0, 0, 1)); s.DayTokens != 30 || s.MonthTokens != 135 {
		t.Errorf("late charge = %+v", s)
	}
}

func TestSeed(t *testing.T) {
	tr := newTracker(t)
	now := time.Now()
	tr.Seed(ScopeKey, "ci", Spend{DayUSD: 1, MonthUSD: 9, DayTokens: 10, MonthTokens: 90}, now)
	tr.Observe(req(now, "ci", "openai", 100))
	tr.Flush()
	if s := tr.Spent(ScopeKey, "ci", now); s.MonthUSD != 10 || s.DayTokens != 110 {
		t.Errorf("seeded = %+v", s)
	}
}

func TestCheck(t *testing.T) {
	tr := newTracker(t)
	now := time.Date(2026, 10, 17, 15, 0, 0, 0, berlin)
	tr.charge(req(now, "ci", "openai", 500)) // 5 USD, 500 tokens
	cases := []struct {
		b     config.Budget
		field string
	}{
		{config.Budget{DailyUSD: 10}, ""},
		{config.Budget{DailyUSD: 5}, "daily_usd"},
		{config.Budget{DailyTokens: 500}, "daily_tokens"},
		{config.Budget{DailyUSD: 10, MonthlyUSD: 4}, "monthly_usd"},
		{config.Budget{MonthlyTokens: 100}, "monthly_tokens"},
	}
	for _, c := range cases {
		x := tr.Check(ScopeKey, "ci", c.b, now)
		if (x == nil) != (c.field == "") || (x != nil && x.Field != c.field) {
			t.Errorf("%+v → %+v, want %q", c.b, x, c.field)
		}
	}
	x := tr.Check(ScopeKey, "ci", config.Budget{DailyUSD: 5}, now)
	if want := "daily_usd 5.00 USD reached (spent 5.00); resets 2026-10-18 00:00 CEST"; x.String() != want {
		t.Errorf("%q", x.String())
	}
	x = tr.Check(ScopeKey, "ci", config.Budget{MonthlyTokens: 100}, now)
	if !strings.HasSuffix(x.String(), "resets 2026-11-01 00:00 CET") || !strings.HasPrefix(x.String(), "monthly_tokens 100 tokens") {
		t.Errorf("%q", x.String())
	}
}

func TestFullQueueChargesInline(t *testing.T) {
	tr := newTracker(t)
	now := time.Now()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 2000 {
				tr.Observe(req(now, "ci", "openai", 1))
			}
		})
	}
	wg.Wait()
	tr.Flush()
	if s := tr.Spent(ScopeKey, "ci", now); s.DayTokens != 16000 {
		t.Errorf("charges lost: %d of 16000", s.DayTokens)
	}
}

func TestUserCountersAndSweep(t *testing.T) {
	tr := newTracker(t)
	now := time.Now()
	e := req(now, "shop", "openai", 100)
	e.User = "alice"
	tr.Observe(e)
	tr.Flush()
	if s := tr.Spent(ScopeUser, UserName("shop", "alice"), now); s.DayTokens != 100 || s.DayUSD != 1 {
		t.Errorf("alice = %+v", s)
	}
	if s := tr.Spent(ScopeUser, UserName("", "alice"), now); s != (Spend{}) {
		t.Error("the same id under another key is another user")
	}
	if ScopeUser.String() != "user" {
		t.Error("scope name")
	}
	// Next month: last month's user counters are dropped on the first charge.
	next := time.Date(now.Year(), now.Month()+1, 2, 12, 0, 0, 0, berlin)
	tr.Seed(ScopeKey, "keep", Spend{MonthTokens: 1}, now)
	e = req(next, "shop", "openai", 1)
	e.User = "bob"
	tr.charge(e)
	tr.mu.RLock()
	_, alice := tr.m[counterKey{ScopeUser, UserName("shop", "alice")}]
	_, bob := tr.m[counterKey{ScopeUser, UserName("shop", "bob")}]
	_, key := tr.m[counterKey{ScopeKey, "keep"}]
	tr.mu.RUnlock()
	if alice || !bob || !key {
		t.Errorf("sweep: alice %v bob %v key %v", alice, bob, key)
	}
}
