// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestEndpointRoutes(t *testing.T) {
	tr := budget.New(time.UTC, func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 100, true })
	t.Cleanup(tr.Close)
	big, pct, high := 50.0, 50.0, "high"
	f := newFixture(t, withEndpoints(func(c *config.Config) {
		ep := c.Endpoints["ticket"]
		ep.Routes = []config.Route{
			{Name: "team", When: config.RouteWhen{Keys: []string{"team"}}, Use: config.RouteUse{Model: "anthropic:claude-haiku-4-5"}},
			{Name: "long", When: config.RouteWhen{InputTokens: &config.Compare{Gt: &big}}, Use: config.RouteUse{Model: "openai:gpt-4.1"}},
			{Name: "urgent", When: config.RouteWhen{Vars: map[string]config.Match{"priority": {Eq: &high}}},
				Use: config.RouteUse{Params: map[string]any{"temperature": 0}}},
			{Name: "saver", When: config.RouteWhen{MonthlySpendPct: &config.Compare{Gte: &pct}}, Use: config.RouteUse{Model: "anthropic:claude-saver"}},
		}
		c.Endpoints["ticket"] = ep
		c.Budgets = config.Budgets{Endpoints: map[string]config.Budget{"ticket": {MonthlyTokens: 100}}}
	}), WithBudgets(tr))
	sent := func() map[string]any {
		var m map[string]any
		_ = json.Unmarshal([]byte(f.last().body), &m)
		return m
	}
	short := `{"variables":{"priority":"low","body":"x"}}`
	if res, _ := f.do("POST", "/gw/ticket", f.open, short); res.StatusCode != 200 || sent()["model"] != "gpt-4o-mini" || f.lastEvent().Extras().Rule != "" {
		t.Errorf("no route: %d %v %q", res.StatusCode, sent()["model"], f.lastEvent().Extras().Rule)
	}
	f.do("POST", "/gw/ticket", f.key, short) // the "team" key
	if f.last().provider != "anthropic" || f.lastEvent().Extras().Rule != "team" || f.lastEvent().Provider != "anthropic" {
		t.Errorf("key route: %+v %+v", f.last(), f.lastEvent())
	}
	f.do("POST", "/gw/ticket", f.open, `{"variables":{"priority":"low","body":"a long ticket text that is well over fifty tokens once the system prompt, the template and this body are counted together, as four characters make a token"}}`)
	if sent()["model"] != "gpt-4.1" || f.lastEvent().Extras().Rule != "long" {
		t.Errorf("long route: %v %q", sent()["model"], f.lastEvent().Extras().Rule)
	}
	f.do("POST", "/gw/ticket", f.open, `{"variables":{"priority":"high","body":"x"}}`)
	if m := sent(); m["temperature"] != 0.0 || m["model"] != "gpt-4o-mini" || f.lastEvent().Extras().Rule != "urgent" {
		t.Errorf("params route: %v", m)
	}
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":60}}`))
	tr.Observe(event.Event{Time: time.Now(), Provider: "openai", Extra: &event.Extra{Endpoint: "ticket"}, Tap: tap})
	tr.Flush()
	f.do("POST", "/gw/ticket", f.open, short)
	if f.last().provider != "anthropic" || f.lastEvent().Model != "claude-saver" || f.lastEvent().Extras().Rule != "saver" {
		t.Errorf("spend route: %s %q", f.last().provider, f.lastEvent().Extras().Rule)
	}
}
