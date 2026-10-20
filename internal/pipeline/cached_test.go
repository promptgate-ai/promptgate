// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func cachedEndpoints(scope string) map[string]config.Endpoint {
	return map[string]config.Endpoint{"faq": {Model: "openai:m", Template: "{{ q }}",
		Variables: map[string]config.Variable{"q": {Type: config.VarText}},
		Cache:     &config.EndpointCache{TTL: config.Duration(time.Minute), Scope: scope}}}
}

func (s *answerer) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func TestCacheServesRepeats(t *testing.T) {
	s := newAnswerer(t, cachedEndpoints(""), "first", "second", "third", "fourth")
	q := `{"variables":{"q":"What is PromptGate?"}}`
	res, body1 := s.send(t, "/gw/faq", q)
	if res.Header.Get(CacheHeader) != "miss" || s.calls() != 1 {
		t.Fatalf("miss: %v %d", res.Header, s.calls())
	}
	res, body2 := s.send(t, "/gw/faq", q)
	if res.Header.Get(CacheHeader) != "hit" || body2 != body1 || s.calls() != 1 {
		t.Fatalf("hit: %s %s %d", res.Header.Get(CacheHeader), body2, s.calls())
	}
	ev := s.events[1]
	if !ev.Extras().CacheHit || ev.Tap != nil || ev.Provider != "openai" || ev.Status != 200 {
		t.Errorf("hit event: %+v", ev)
	}
	// Another question, another key (passthrough credential), a stream:
	// all misses. The stream is replayed as a stream.
	s.send(t, "/gw/faq", `{"variables":{"q":"Other?"}}`)
	req := `{"variables":{"q":"What is PromptGate?"},"stream":true}`
	s.send(t, "/gw/faq", req)
	res, body := s.send(t, "/gw/faq", req)
	if s.calls() != 3 || res.Header.Get(CacheHeader) != "hit" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") ||
		!strings.Contains(body, "data: ") {
		t.Errorf("stream replay: %d %s %s", s.calls(), res.Header, body)
	}
}

func TestCacheScopeAndErrors(t *testing.T) {
	s := newAnswerer(t, cachedEndpoints(""), "500", "ok", "ok2")
	q := `{"variables":{"q":"x"}}`
	if res, _ := s.send(t, "/gw/faq", q); res.StatusCode != 500 {
		t.Fatal(res.StatusCode)
	}
	if res, _ := s.send(t, "/gw/faq", q); res.StatusCode != 200 || res.Header.Get(CacheHeader) != "miss" {
		t.Errorf("errors are not cached: %d %s", res.StatusCode, res.Header.Get(CacheHeader))
	}
	// Another caller credential never shares the answer.
	res, _ := s.send(t, "/gw/faq", q, "Authorization", "Bearer sk-other")
	if res.Header.Get(CacheHeader) != "miss" || s.calls() != 3 {
		t.Errorf("other credential: %s %d", res.Header.Get(CacheHeader), s.calls())
	}
}

// Two callers with different e-mail addresses send the same masked
// request: the second is a cache hit, and gets its own address back.
func TestCacheRestoresPerRequest(t *testing.T) {
	s := newAnswererWith(t, cachedEndpoints("endpoint"), func(c *config.Config) {
		c.Guardrails = config.Guardrails{Rules: config.GuardRules{"pii": {"action": "redact"}}}
	}, "ECHO")
	_, first := s.send(t, "/gw/faq", `{"variables":{"q":"mail ada@example.com"}}`)
	res, second := s.send(t, "/gw/faq", `{"variables":{"q":"mail bob@example.org"}}`)
	if s.calls() != 1 || res.Header.Get(CacheHeader) != "hit" {
		t.Fatalf("expected a hit: %d %s", s.calls(), res.Header.Get(CacheHeader))
	}
	if strings.Contains(s.bodies[0], "ada@example.com") {
		t.Fatalf("the provider saw the address: %s", s.bodies[0])
	}
	if !strings.Contains(first, "ada@example.com") || !strings.Contains(second, "bob@example.org") ||
		strings.Contains(second, "ada@example.com") {
		t.Errorf("first %s\nsecond %s", first, second)
	}
}

func TestCacheConfig(t *testing.T) {
	for name, c := range map[string]config.EndpointCache{
		"no ttl":    {},
		"bad scope": {TTL: config.Duration(time.Minute), Scope: "team"},
	} {
		cfg := config.Default()
		cfg.Endpoints = map[string]config.Endpoint{"e": {Model: "m", Cache: &c}}
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: valid", name)
		}
	}
	cfg := config.Default()
	cfg.Endpoints = map[string]config.Endpoint{"e": {Model: "m", Cache: &config.EndpointCache{TTL: 1}, Sessions: &config.EndpointSessions{}}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "don't combine") {
		t.Errorf("cache + sessions: %v", err)
	}
}
