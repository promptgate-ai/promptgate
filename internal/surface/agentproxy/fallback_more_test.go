// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
)

func TestSpilloverOnProviderBudget(t *testing.T) {
	tr := budget.New(time.UTC, func(event.Event) (float64, bool) { return 0, false })
	t.Cleanup(tr.Close)
	spend(tr, "", "anthropic", 10)
	c := newChain(t, func(cfg *config.Config) {
		cfg.Budgets.Providers = map[string]config.Budget{"anthropic": {DailyTokens: 10}}
	}, WithBudgets(tr))
	if code, _, e := c.ask(c.key, "smart"); code != 200 || e.Provider != "openai" {
		t.Errorf("budget spillover: %d %+v", code, e)
	}
	// Without a fallback the provider budget answers.
	if code, body, _ := c.ask(c.key, "anthropic:claude"); code != 402 || !strings.Contains(body, "provider anthropic") {
		t.Errorf("no alias: %d %s", code, body)
	}
}

func TestAnthropicRouteSkipsOpenAIFallbacks(t *testing.T) {
	c := newChain(t, func(cfg *config.Config) {
		m := cfg.Models["smart"]
		m.Fallbacks = []string{"openai:gpt-4o", "anthropic:claude-haiku"}
		cfg.Models["smart"] = m
	})
	c.set(map[string]int{"anthropic": 529})
	req, _ := http.NewRequest("POST", c.gw.URL+"/v1/messages", strings.NewReader(`{"model":"smart","max_tokens":5,"messages":[]}`))
	req.Header.Set("X-Api-Key", c.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	// openai can't speak Messages yet, so the chain is anthropic → anthropic;
	// both answer 529 and the last answer is passed through.
	if res.StatusCode != 529 || c.status["openai#hits"] != 0 || c.status["anthropic#hits"] != 2 ||
		!strings.Contains(c.got["anthropic"], "claude-haiku") {
		t.Errorf("%d %s hits=%v", res.StatusCode, b, c.status)
	}
}

func TestUnusableFallbacksAreExplained(t *testing.T) {
	c := newChain(t, func(cfg *config.Config) {
		cfg.Providers["anthropic"] = config.Provider{BaseURL: "http://127.0.0.1:1/v1", APIKey: "k"}
	})
	code, body, _ := c.ask("sk-ant-mine", "smart")
	if code != 502 || !strings.Contains(body, "anthropic is unreachable (fallbacks not usable: fallback provider openai needs a pg_ key") {
		t.Errorf("%d %s", code, body)
	}
}
