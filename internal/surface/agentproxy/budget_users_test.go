// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// spendAs books tokens for an end user, as the tracker sees it: under
// the id as logged.
func spendAs(tr *budget.Tracker, key, logged string, tokens string) {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":` + tokens + `}}`))
	tr.Observe(event.Event{Time: time.Now(), Key: key, User: logged, Provider: "openai", Tap: tap})
	tr.Flush()
}

func TestUserBudget(t *testing.T) {
	f, tr := budgetFixture(t, config.Budgets{Users: map[string]config.Budget{"*": {DailyUSD: 1}, "vip": {DailyUSD: 5}}})
	as := func(key, user string) (int, string) {
		res, body := f.do("POST", "/v1/chat/completions", key, `{"model":"m"}`, "X-PromptGate-User", user)
		return res.StatusCode, body
	}
	spendAs(tr, "team", "alice", "100") // 1.00 USD
	code, body := as(f.key, "alice")
	if code != 402 || !strings.Contains(body, "budget exceeded for this user: daily_usd 1.00 USD reached") || strings.Contains(body, "alice") {
		t.Fatalf("alice over budget: %d %s", code, body)
	}
	// Counted per key; other users and the named entry are unaffected.
	if code, body := as(f.open, "alice"); code != 200 {
		t.Errorf("alice under another key: %d %s", code, body)
	}
	spendAs(tr, "team", "vip", "300")
	if code, _ := as(f.key, "vip"); code != 200 {
		t.Errorf("vip has its own budget: %d", code)
	}
	if code, _ := as(f.key, "bob"); code != 200 {
		t.Errorf("bob: %d", code)
	}
}

func TestUserBudgetHashed(t *testing.T) {
	tr := budget.New(time.UTC, func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 100, true })
	t.Cleanup(tr.Close)
	f := newFixture(t, func(c *config.Config) {
		c.Users.Log, c.Users.HashKey = "hashed", "0123456789abcdef"
		c.Budgets = config.Budgets{Users: map[string]config.Budget{"alice": {DailyTokens: 10}}}
	}, WithBudgets(tr))
	if res, _ := f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`, "X-PromptGate-User", "alice"); res.StatusCode != 200 {
		t.Fatalf("first: %d", res.StatusCode)
	}
	// The named entry is the id sent; the counter is what was logged.
	spendAs(tr, "team", f.lastUser(), "10")
	if res, body := f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`, "X-PromptGate-User", "alice"); res.StatusCode != 402 {
		t.Errorf("hashed counter must match the named budget: %d %s", res.StatusCode, body)
	}
}
