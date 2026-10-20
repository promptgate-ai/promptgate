// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestBudgetLinesExpandWildcards(t *testing.T) {
	cfg := config.Default()
	cfg.Keys = []config.Key{{Name: "a"}, {Name: "b"}}
	cfg.Endpoints = map[string]config.Endpoint{"chat": {Model: "m"}}
	cfg.Budgets = config.Budgets{
		Keys:      map[string]config.Budget{"*": {DailyUSD: 1}, "b": {MonthlyTokens: 10}},
		Providers: map[string]config.Budget{"*": {DailyTokens: 5}},
		Endpoints: map[string]config.Budget{"*": {MonthlyUSD: 3}},
	}
	lines := Lines(cfg, store.Spending{Keys: map[string]store.Spend{"a": {DayUSD: 0.5}},
		Providers: map[string]store.Spend{"openai": {DayTokens: 3}, "groq": {DayTokens: 1}},
		Endpoints: map[string]store.Spend{"chat": {MonthUSD: 1}}})
	got := []string{}
	for _, l := range lines {
		got = append(got, l.Scope+":"+l.Name+":"+l.Field)
	}
	want := "key:a:daily_usd key:b:monthly_tokens provider:groq:daily_tokens provider:openai:daily_tokens endpoint:chat:monthly_usd"
	if strings.Join(got, " ") != want {
		t.Errorf("lines = %v", got)
	}
}

func TestShare(t *testing.T) {
	if s := (Line{Used: 3, Limit: 4}).Share(); s != 0.75 {
		t.Errorf("share %v", s)
	}
	if s := (Line{Used: 3}).Share(); s != 0 {
		t.Errorf("no limit: %v", s)
	}
}
