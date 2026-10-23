// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
)

func received(s *ops.Subscription) []ops.Event {
	var out []ops.Event
	for {
		select {
		case e := <-s.Events():
			out = append(out, e)
		default:
			return out
		}
	}
}

func TestBudgetEvents(t *testing.T) {
	tr := newTracker(t)
	bus := ops.New()
	sub := bus.Subscribe("test", 16, nil)
	tr.SetEvents(bus)
	now := time.Now()
	b := config.Budget{DailyTokens: 100, MonthlyUSD: 50}
	tr.Observe(req(now, "ci", "openai", 70))
	tr.Flush()
	tr.Check(ScopeKey, "ci", b, now)
	if got := received(sub); len(got) != 0 {
		t.Fatalf("70 %% fired: %+v", got)
	}
	tr.Observe(req(now, "ci", "openai", 15))
	tr.Flush()
	for range 3 {
		tr.Check(ScopeKey, "ci", b, now)
	}
	got := received(sub)
	if len(got) != 1 || got[0].Type != ops.BudgetWarning {
		t.Fatalf("85 %%: %+v", got)
	}
	d := got[0].Data
	if d["scope"] != "key" || d["name"] != "ci" || d["field"] != "daily_tokens" || d["limit"] != 100.0 ||
		d["spent"] != 85.0 || d["reset"] == "" {
		t.Fatalf("warning data = %+v", d)
	}
	tr.Observe(req(now, "ci", "openai", 20))
	tr.Flush()
	if x := tr.Check(ScopeKey, "ci", b, now); x == nil {
		t.Fatal("not exceeded")
	}
	tr.Check(ScopeKey, "ci", b, now)
	got = received(sub)
	if len(got) != 1 || got[0].Type != ops.BudgetExceeded || got[0].Data["spent"] != 105.0 {
		t.Fatalf("105 %%: %+v", got)
	}
}

func TestBudgetEventNames(t *testing.T) {
	tr := newTracker(t)
	bus := ops.New()
	sub := bus.Subscribe("test", 16, nil)
	tr.SetEvents(bus)
	now := time.Now()
	e := req(now, "ci", "openai", 100)
	e.User = "u-7f3a"
	tr.Observe(e)
	tr.Flush()
	b := config.Budget{DailyTokens: 100}
	tr.Check(ScopeTotal, "", b, now)
	tr.Check(ScopeUser, UserName("ci", "u-7f3a"), b, now)
	got := received(sub)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if _, named := got[0].Data["name"]; named || got[0].Data["scope"] != "total" {
		t.Fatalf("total = %+v", got[0].Data)
	}
	if d := got[1].Data; d["scope"] != "user" || d["key"] != "ci" || d["user"] != "u-7f3a" {
		t.Fatalf("user = %+v", d)
	}
}

func TestBudgetWithoutEvents(t *testing.T) {
	tr := newTracker(t) // no bus: Check works as before
	now := time.Now()
	tr.Observe(req(now, "ci", "openai", 100))
	tr.Flush()
	if tr.Check(ScopeKey, "ci", config.Budget{DailyTokens: 100}, now) == nil {
		t.Fatal("not exceeded")
	}
}
