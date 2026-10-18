// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func withGuards(rules config.GuardRules, keys map[string]config.GuardRules) func(*config.Config) {
	return func(c *config.Config) {
		withAliases(c)
		c.Guardrails = config.Guardrails{Rules: rules, Keys: keys}
	}
}

func (f *fixture) upstreamHits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.hits)
}

func (f *fixture) lastGuard() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.events[len(f.events)-1].Guard
}

func TestGuardBlocks(t *testing.T) {
	f := newFixture(t, withGuards(config.GuardRules{"keywords": {"words": []any{"Project Falcon"}}}, nil))
	res, body := f.do("POST", "/v1/chat/completions", "sk-c",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"Status of project falcon?"}]}`)
	if res.StatusCode != 422 || !strings.Contains(body, `"type":"invalid_request_error"`) ||
		!strings.Contains(body, "Request blocked by guardrail keywords: keyword detected.") || f.upstreamHits() != 0 {
		t.Fatalf("openai: %d %s (upstream hits %d)", res.StatusCode, body, f.upstreamHits())
	}
	if g := f.lastGuard(); g != "keywords: blocked keyword" {
		t.Errorf("event guard = %q", g)
	}
	res, body = f.do("POST", "/v1/messages", "sk-ant-x",
		`{"model":"claude","max_tokens":5,"messages":[{"role":"user","content":[{"type":"text","text":"project FALCON"}]}]}`)
	if res.StatusCode != 422 || !strings.Contains(body, `"type":"error"`) || f.upstreamHits() != 0 {
		t.Errorf("anthropic: %d %s", res.StatusCode, body)
	}
	// The system prompt is the developer's: keywords read user content only.
	res, _ = f.do("POST", "/v1/chat/completions", "sk-c",
		`{"model":"gpt-4o","messages":[{"role":"system","content":"Never discuss Project Falcon."},{"role":"user","content":"hi"}]}`)
	if res.StatusCode != 200 || f.lastGuard() != "" {
		t.Errorf("system prompt flagged: %d %q", res.StatusCode, f.lastGuard())
	}
}

func TestGuardMasksBeforeAliasRewrite(t *testing.T) {
	f := newFixture(t, withGuards(config.GuardRules{"keywords": {"words": []any{"falcon"}, "action": "mask"}}, nil))
	res, body := f.do("POST", "/v1/chat/completions", "sk-c",
		`{"messages":[{"role":"user","content":"is \"falcon\" ready?"}],"model":"fast"}`)
	if res.StatusCode != 200 {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	got := f.last()
	// Masking moved the model field; the alias still rewrote it correctly.
	if got.provider != "groq" || !strings.Contains(got.body, `is \"[KEYWORD]\" ready?`) || !strings.Contains(got.body, `"model":"llama-3.3-70b"`) {
		t.Errorf("upstream got %s via %s", got.body, got.provider)
	}
	if g := f.lastGuard(); g != "keywords: masked keyword" {
		t.Errorf("event guard = %q", g)
	}
}

func TestGuardKeyOverrideAndLength(t *testing.T) {
	f := newFixture(t, withGuards(
		config.GuardRules{"keywords": {"words": []any{"falcon"}}, "length": {"max_chars": 20}},
		map[string]config.GuardRules{"open": {"keywords": {"action": "log"}, "length": {"enabled": false}}}))
	msg := `{"model":"gpt-4o","messages":[{"role":"user","content":"falcon falcon, long enough"}]}`
	if res, body := f.do("POST", "/v1/chat/completions", "sk-c", msg); res.StatusCode != 422 {
		t.Errorf("global rules: %d %s", res.StatusCode, body)
	}
	// The "open" key only logs keywords and has no length limit.
	res, body := f.do("POST", "/v1/chat/completions", f.open, msg)
	if res.StatusCode != 200 || f.lastGuard() != "keywords: logged keyword×2" {
		t.Errorf("key override: %d %s %q", res.StatusCode, body, f.lastGuard())
	}
	res, body = f.do("POST", "/v1/chat/completions", "sk-c", `{"model":"gpt-4o","messages":[{"role":"user","content":"`+strings.Repeat("x", 21)+`"}]}`)
	if res.StatusCode != 422 || !strings.Contains(body, "input too long (21 characters, max 20)") {
		t.Errorf("length: %d %s", res.StatusCode, body)
	}
	if res, body := f.do("POST", "/v1/chat/completions", "sk-c", `{"model":"gpt-4o","messages":[`); res.StatusCode != 400 {
		t.Errorf("invalid JSON: %d %s", res.StatusCode, body)
	}
}

func TestGuardMaskReachesTranslation(t *testing.T) {
	f := newFixture(t, withGuards(config.GuardRules{"keywords": {"words": []any{"falcon"}, "action": "mask"}}, nil))
	f.do("POST", "/v1/messages", "sk-c", `{"model":"groq:llama","max_tokens":5,"messages":[{"role":"user","content":"falcon"}]}`)
	if got := f.last(); got.provider != "groq" || !strings.Contains(got.body, "[KEYWORD]") || strings.Contains(got.body, "falcon") {
		t.Errorf("translated request not masked: %s", got.body)
	}
}
