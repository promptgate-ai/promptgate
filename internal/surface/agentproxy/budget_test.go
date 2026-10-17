// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// budgetFixture serves with budgets b; the tracker prices a token at 1 ¢.
func budgetFixture(t *testing.T, b config.Budgets) (*fixture, *budget.Tracker) {
	t.Helper()
	tr := budget.New(time.UTC, func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 100, true })
	t.Cleanup(tr.Close)
	return newFixture(t, func(c *config.Config) { c.Budgets = b }, WithBudgets(tr)), tr
}

// spend books tokens as if a request had used them.
func spend(tr *budget.Tracker, key, provider string, tokens int) {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":` + strconv.Itoa(tokens) + `}}`))
	tr.Observe(event.Event{Time: time.Now(), Key: key, Provider: provider, Tap: tap})
	tr.Flush()
}

func TestKeyBudget(t *testing.T) {
	f, tr := budgetFixture(t, config.Budgets{Keys: map[string]config.Budget{"team": {DailyUSD: 1}, "*": {DailyTokens: 50}}})
	if res, _ := f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`); res.StatusCode != 200 {
		t.Fatalf("under budget: %d", res.StatusCode)
	}
	spend(tr, "team", "openai", 100) // 1.00 USD
	res, body := f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`)
	if res.StatusCode != 402 || !strings.Contains(body, "budget exceeded for key team: daily_usd 1.00 USD reached") ||
		!strings.Contains(body, `"code":"promptgate_insufficient_quota"`) {
		t.Fatalf("over budget: %d %s", res.StatusCode, body)
	}
	// "*" covers the other key with its own counter.
	spend(tr, "open", "openai", 50)
	if res, body := f.do("POST", "/v1/chat/completions", f.open, `{"model":"m"}`); res.StatusCode != 402 || !strings.Contains(body, "daily_tokens 50 tokens") {
		t.Errorf("open key: %d %s", res.StatusCode, body)
	}
	// Passthrough callers have no key budget.
	if res, _ := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"m"}`); res.StatusCode != 200 {
		t.Errorf("passthrough: %d", res.StatusCode)
	}
	// Anthropic routes refuse in Anthropic's error shape.
	res, body = f.do("POST", "/v1/messages", f.key, `{"model":"c"}`)
	if res.StatusCode != 402 || !strings.Contains(body, `"type":"error"`) || !strings.Contains(body, `"billing_error"`) {
		t.Errorf("anthropic shape: %d %s", res.StatusCode, body)
	}
}

func TestProviderAndTotalBudgets(t *testing.T) {
	f, tr := budgetFixture(t, config.Budgets{
		Total:     config.Budget{MonthlyUSD: 10},
		Providers: map[string]config.Budget{"anthropic": {MonthlyTokens: 10}},
	})
	spend(tr, "", "anthropic", 10)
	if res, body := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"anthropic:c"}`); res.StatusCode != 402 || !strings.Contains(body, "provider anthropic: monthly_tokens") {
		t.Errorf("provider: %d %s", res.StatusCode, body)
	}
	if res, _ := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"m"}`); res.StatusCode != 200 {
		t.Errorf("openai unaffected: %d", res.StatusCode)
	}
	spend(tr, "", "openai", 990) // total now 10.00 USD
	if res, body := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"m"}`); res.StatusCode != 402 || !strings.Contains(body, "for total: monthly_usd 10.00 USD") {
		t.Errorf("total: %d %s", res.StatusCode, body)
	}
}

func TestBudgetRefusalSparesRateLimit(t *testing.T) {
	tr := budget.New(time.UTC, func(event.Event) (float64, bool) { return 0, false })
	t.Cleanup(tr.Close)
	spend(tr, "", "anthropic", 1)
	f := newFixture(t, func(c *config.Config) {
		c.Budgets = config.Budgets{Providers: map[string]config.Budget{"anthropic": {DailyTokens: 1}}}
		c.Limits.Keys = map[string]config.Limit{"open": slow(1)}
	}, WithBudgets(tr))
	if res, _ := f.do("POST", "/v1/chat/completions", f.open, `{"model":"anthropic:c"}`); res.StatusCode != 402 {
		t.Fatalf("anthropic over budget: %d", res.StatusCode)
	}
	// The 402 came before the rate limit, so the key's only token is left.
	if res, body := f.do("POST", "/v1/chat/completions", f.open, `{"model":"m"}`); res.StatusCode != 200 {
		t.Errorf("rate token spent on a refused request: %d %s", res.StatusCode, body)
	}
}
