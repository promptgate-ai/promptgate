// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func routed(t *testing.T) *Endpoint {
	t.Helper()
	gt := 8000.0
	pct := 80.0
	high := "high"
	set, err := CompileAll(map[string]config.Endpoint{"e": {
		Model: "fast", Template: "{{ priority }} {{ body }}",
		Variables: map[string]config.Variable{"priority": {}, "body": {}},
		Routes: []config.Route{
			{Name: "vip", When: config.RouteWhen{Keys: []string{"vip"}, Users: []string{"ceo"}}, Use: config.RouteUse{Model: "best"}},
			{Name: "long", When: config.RouteWhen{InputTokens: &config.Compare{Gt: &gt}}, Use: config.RouteUse{Model: "long"}},
			{Name: "tight", When: config.RouteWhen{MonthlySpendPct: &config.Compare{Gte: &pct}},
				Use: config.RouteUse{Model: "cheap", Params: map[string]any{"max_tokens": 100}}},
			{Name: "urgent", When: config.RouteWhen{Vars: map[string]config.Match{"priority": {Eq: &high}}}, Use: config.RouteUse{Model: "fast-big"}},
			{Name: "night", When: config.RouteWhen{TimeOfDay: &config.TimeOfDay{Between: []string{"22:00", "06:00"}},
				Weekdays: []string{"mon", "tue", "wed", "thu", "fri"}}, Use: config.RouteUse{Model: "batch"}},
		},
	}}, time.FixedZone("CET", 3600))
	if err != nil {
		t.Fatal(err)
	}
	e, _ := set.Get("e")
	return e
}

func TestRouteFirstMatchWins(t *testing.T) {
	e := routed(t)
	monday := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC) // 13:00 CET
	in := func(mod func(*RouteInput)) RouteInput {
		r := RouteInput{Now: monday, Key: "app", Values: []string{"body", "low"},
			InputTokens: func() int { return 100 }, Messages: func() int { return 2 },
			SpendPct: func() (float64, bool) { return 0, false }}
		if mod != nil {
			mod(&r)
		}
		return r
	}
	for _, c := range []struct {
		want string
		mod  func(*RouteInput)
	}{
		{"", nil},
		{"vip", func(r *RouteInput) { r.Key, r.User = "vip", "ceo" }},
		{"", func(r *RouteInput) { r.Key = "vip" }}, // both must hold
		{"long", func(r *RouteInput) { r.InputTokens = func() int { return 9000 } }},
		{"tight", func(r *RouteInput) { r.SpendPct = func() (float64, bool) { return 85, true } }},
		{"urgent", func(r *RouteInput) { r.Values[1] = "high" }},
		{"long", func(r *RouteInput) { r.Values[1] = "high"; r.InputTokens = func() int { return 9000 } }}, // order
		{"night", func(r *RouteInput) { r.Now = time.Date(2026, 10, 19, 21, 30, 0, 0, time.UTC) }},         // 22:30 CET
		{"night", func(r *RouteInput) { r.Now = time.Date(2026, 10, 20, 4, 0, 0, 0, time.UTC) }},           // 05:00 Tue
		{"", func(r *RouteInput) { r.Now = time.Date(2026, 10, 18, 22, 0, 0, 0, time.UTC) }},               // Sunday night
		{"", func(r *RouteInput) { r.Now = time.Date(2026, 10, 19, 5, 0, 0, 0, time.UTC) }},                // 06:00: window ends
	} {
		got := ""
		if r := e.Route(in(c.mod)); r != nil {
			got = r.Name
		}
		if got != c.want {
			t.Errorf("want %q, got %q", c.want, got)
		}
	}
	if r := e.Route(in(func(r *RouteInput) { r.SpendPct = func() (float64, bool) { return 90, true } })); r == nil ||
		len(r.Params) != 1 || string(r.Params[0].Raw) != "100" || r.Model != "cheap" {
		t.Errorf("tight rule: %+v", r)
	}
}

func TestRouteUnknownVariable(t *testing.T) {
	x := "x"
	_, err := Compile("e", config.Endpoint{Model: "m", Routes: []config.Route{
		{Name: "r", When: config.RouteWhen{Vars: map[string]config.Match{"nope": {Eq: &x}}}, Use: config.RouteUse{Model: "m2"}},
	}})
	if err == nil {
		t.Error("a route on an unknown variable must not compile")
	}
}
