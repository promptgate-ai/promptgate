// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// slow allows n requests per hour, so nothing refills during a test.
func slow(n int64) config.Limit { return config.Limit{Requests: config.Rate{N: n, Per: time.Hour}} }

func TestKeyLimit(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		c.Limits.Keys = map[string]config.Limit{"team": slow(2), "*": slow(1)}
	})
	for i := range 2 {
		if res, _ := f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`); res.StatusCode != 200 {
			t.Fatalf("request %d: %d", i, res.StatusCode)
		}
	}
	res, body := f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`)
	if res.StatusCode != 429 || !strings.Contains(body, "rate limit exceeded for key team (2/h)") || !strings.Contains(body, `"type":"rate_limit_error"`) {
		t.Fatalf("over limit: %d %s", res.StatusCode, body)
	}
	if ra := res.Header.Get("Retry-After"); ra != "1800" {
		t.Errorf("Retry-After = %q, want 1800 (half of an hour per token)", ra)
	}
	// "*" gives every other key its own bucket.
	if res, _ := f.do("POST", "/v1/chat/completions", f.open, `{"model":"m"}`); res.StatusCode != 200 {
		t.Errorf("open key's first request: %d", res.StatusCode)
	}
	// Passthrough callers have no pg_ key, so key limits don't apply.
	for range 3 {
		if res, _ := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"m"}`); res.StatusCode != 200 {
			t.Fatalf("passthrough: %d", res.StatusCode)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.events[2]; e.Status != 429 || e.Key != "team" || e.Err == nil {
		t.Errorf("rejection not logged: %+v", e)
	}
}

func TestProviderAndModelLimits(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		withAliases(c)
		c.Limits.Models = map[string]config.Limit{"fast": slow(1)}
		c.Limits.Providers = map[string]config.Limit{"openai": slow(1)}
	})
	f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"fast"}`)
	res, body := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"fast"}`)
	if res.StatusCode != 429 || !strings.Contains(body, "model fast") {
		t.Errorf("model limit: %d %s", res.StatusCode, body)
	}
	f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"gpt"}`)
	res, body = f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"gpt"}`)
	if res.StatusCode != 429 || !strings.Contains(body, "provider openai") {
		t.Errorf("provider limit: %d %s", res.StatusCode, body)
	}
	if res, _ := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"groq:x"}`); res.StatusCode != 200 {
		t.Errorf("unlimited provider: %d", res.StatusCode)
	}
}

func TestRefusedRequestRefundsEarlierBuckets(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		c.Limits.Keys = map[string]config.Limit{"open": slow(2)}
		c.Limits.Providers = map[string]config.Limit{"anthropic": slow(1)}
	})
	f.do("POST", "/v1/chat/completions", f.open, `{"model":"anthropic:c"}`) // key 1/2, anthropic 1/1
	if res, _ := f.do("POST", "/v1/chat/completions", f.open, `{"model":"anthropic:c"}`); res.StatusCode != 429 {
		t.Fatalf("anthropic should be exhausted: %d", res.StatusCode)
	}
	// The refused request must not have used up the key's second token.
	if res, body := f.do("POST", "/v1/chat/completions", f.open, `{"model":"m"}`); res.StatusCode != 200 {
		t.Errorf("key token lost to a refused request: %d %s", res.StatusCode, body)
	}
}

func TestLimitsSurviveReload(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	t.Cleanup(up.Close)
	build := func(n int64) *snapshot.Snapshot {
		cfg := config.Default()
		cfg.Providers = map[string]config.Provider{"openai": {BaseURL: up.URL}}
		cfg.Limits.Providers = map[string]config.Limit{"openai": slow(n)}
		s, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var cur atomic.Pointer[snapshot.Snapshot]
	cur.Store(build(1))
	mux := http.NewServeMux()
	New(cur.Load, proxy.NewForwarder(proxy.NewPool()), nil).Register(mux, "", AgentProxyRoutes)
	call := func() int {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer sk-client")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if call() != 200 || call() != 429 {
		t.Fatal("limit of 1 not enforced")
	}
	cur.Store(build(1)) // reload with the same limit: the spent token stays spent
	if code := call(); code != 429 {
		t.Errorf("reload reset the bucket: %d", code)
	}
	if hits.Load() != 1 {
		t.Errorf("upstream hits = %d", hits.Load())
	}
}
