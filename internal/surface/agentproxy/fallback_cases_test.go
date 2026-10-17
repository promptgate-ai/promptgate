// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestFallbackOnUpstreamFailure(t *testing.T) {
	c := newChain(t, nil)
	c.set(map[string]int{"anthropic": 529})
	code, body, e := c.ask(c.key, "smart")
	if code != 200 || !strings.Contains(body, `"from":"openai"`) || e.Provider != "openai" || e.Model != "gpt-4o" || e.Fallback != "anthropic 529" {
		t.Fatalf("%d %s %+v", code, body, e)
	}
	// A provider:model fallback keeps the alias's system prompt.
	if m := c.sentTo("openai"); m["model"] != "gpt-4o" || !strings.Contains(c.got["openai"], "Think.") {
		t.Errorf("openai got %v", m)
	}

	c.set(map[string]int{"openai": 503})
	code, body, e = c.ask(c.key, "smart")
	if code != 200 || !strings.Contains(body, `"from":"groq"`) || e.Fallback != "anthropic 529, openai 503" {
		t.Fatalf("second fallback: %d %s %+v", code, body, e)
	}
	// An alias fallback brings its own system prompt and params.
	if m := c.sentTo("groq"); m["model"] != "llama" || m["temperature"] != 0.1 || !strings.Contains(c.got["groq"], "Be brief.") {
		t.Errorf("groq got %s", c.got["groq"])
	}

	// The last candidate's answer reaches the client unchanged.
	c.set(map[string]int{"groq": 500})
	code, body, e = c.ask(c.key, "smart")
	if code != 500 || !strings.Contains(body, `"from":"groq"`) || e.Status != 500 || e.Fallback != "anthropic 529, openai 503" {
		t.Errorf("all failing: %d %s %+v", code, body, e)
	}
}

func TestNoFallbackOnClientErrors(t *testing.T) {
	c := newChain(t, nil)
	c.set(map[string]int{"anthropic": 400})
	if code, body, e := c.ask(c.key, "smart"); code != 400 || !strings.Contains(body, "anthropic") || e.Fallback != "" {
		t.Errorf("400 must pass through: %d %s %+v", code, body, e)
	}
	// Requests that don't name an alias have no fallbacks.
	c.set(map[string]int{"openai": 503})
	if code, _, _ := c.ask(c.key, "gpt-4o"); code != 503 {
		t.Errorf("plain model: %d", code)
	}
}

func TestFallbackOnAndUnreachable(t *testing.T) {
	c := newChain(t, func(cfg *config.Config) {
		m := cfg.Models["smart"]
		m.FallbackOn = []string{"529"}
		cfg.Models["smart"] = m
	})
	c.set(map[string]int{"anthropic": 503})
	if code, _, _ := c.ask(c.key, "smart"); code != 503 {
		t.Errorf("503 is not in fallback_on: %d", code)
	}
	// Not listed either: an unreachable primary is answered with 502.
	c2 := newChain(t, func(cfg *config.Config) {
		m := cfg.Models["smart"]
		m.FallbackOn = []string{"5xx"}
		cfg.Models["smart"] = m
		cfg.Providers["anthropic"] = config.Provider{BaseURL: "http://127.0.0.1:1/v1", APIKey: "k"}
	})
	if code, body, _ := c2.ask(c2.key, "smart"); code != 502 || !strings.Contains(body, "anthropic is unreachable") {
		t.Errorf("unreachable without trigger: %d %s", code, body)
	}
	c3 := newChain(t, func(cfg *config.Config) {
		cfg.Providers["anthropic"] = config.Provider{BaseURL: "http://127.0.0.1:1/v1", APIKey: "k"}
	})
	if code, _, e := c3.ask(c3.key, "smart"); code != 200 || e.Fallback != "anthropic unreachable" {
		t.Errorf("unreachable with default trigger: %d %+v", code, e)
	}
}

func TestPassthroughKeyStaysWithItsProvider(t *testing.T) {
	c := newChain(t, nil)
	c.set(map[string]int{"anthropic": 529})
	// sk-ant-… belongs to anthropic; openai and groq would need pg_ keys.
	code, body, e := c.ask("sk-ant-mine", "smart")
	if code != 529 || e.Provider != "anthropic" || e.Fallback != "" {
		t.Errorf("%d %s %+v", code, body, e)
	}
	c.mu.Lock()
	hits := c.status["openai#hits"] + c.status["groq#hits"]
	c.mu.Unlock()
	if hits != 0 {
		t.Errorf("passthrough key sent to other providers %d times", hits)
	}
}

func TestSpilloverOnProviderLimitAndBudget(t *testing.T) {
	c := newChain(t, func(cfg *config.Config) {
		cfg.Limits.Providers = map[string]config.Limit{"anthropic": slow(1)}
		cfg.Limits.Keys = map[string]config.Limit{"team": slow(5)}
	})
	if _, _, e := c.ask(c.key, "smart"); e.Provider != "anthropic" {
		t.Fatalf("first: %+v", e)
	}
	code, _, e := c.ask(c.key, "smart")
	if code != 200 || e.Provider != "openai" || e.Fallback != "anthropic rate-limited" {
		t.Errorf("spillover: %d %+v", code, e)
	}
	// Plain anthropic traffic still gets the limit's 429.
	code, body, _ := c.ask(c.key, "anthropic:claude")
	if code != 429 || !strings.Contains(body, "provider anthropic") {
		t.Errorf("no alias: %d %s", code, body)
	}
}

func TestEveryCandidateRefusedOrFailed(t *testing.T) {
	c := newChain(t, func(cfg *config.Config) {
		cfg.Limits.Providers = map[string]config.Limit{"anthropic": slow(1), "openai": slow(1), "groq": slow(1)}
		cfg.Limits.Keys = map[string]config.Limit{"team": slow(5)}
	})
	c.ask(c.key, "anthropic:x")
	c.ask(c.key, "gpt")
	c.ask(c.key, "groq:x") // key: 2 left, every provider: 0 left
	// Nothing reaches a provider: 429, and the key token is refunded — so
	// three more tries still fail on the providers, never on the key.
	for i := range 3 {
		code, body, _ := c.ask(c.key, "smart")
		if code != 429 || !strings.Contains(body, "provider anthropic") {
			t.Fatalf("all limited, try %d: %d %s", i, code, body)
		}
	}

	c2 := newChain(t, func(cfg *config.Config) {
		cfg.Limits.Providers = map[string]config.Limit{"groq": slow(1)}
	})
	c2.ask(c2.key, "groq:x")
	c2.set(map[string]int{"anthropic": 529, "openai": 502})
	code, body, e := c2.ask(c2.key, "smart")
	if code != 503 || !strings.Contains(body, "no provider could serve the request: anthropic 529, openai 502, groq rate-limited") ||
		e.Fallback == "" {
		t.Errorf("mixed: %d %s %+v", code, body, e)
	}
}
