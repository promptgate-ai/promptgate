// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// seen is what one upstream received.
type seen struct {
	provider, path, auth, apiKey, version, body string
	header                                      http.Header
}

type fixture struct {
	t      *testing.T
	gw     *httptest.Server
	mu     sync.Mutex
	hits   []seen
	events []event.Event
	key    string // valid pg_ key restricted to openai + anthropic
	open   string // valid unrestricted pg_ key
}

func newFixture(t *testing.T, mutate func(*config.Config), opts ...Option) *fixture {
	t.Helper()
	f := &fixture{t: t}
	upstream := func(name string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.hits = append(f.hits, seen{name, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"),
				r.Header.Get("Anthropic-Version"), string(b), r.Header.Clone()})
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":"`+name+`"}`)
		}))
		t.Cleanup(srv.Close)
		return srv.URL + "/v1"
	}
	restricted, h1, _ := auth.Generate()
	open, h2, _ := auth.Generate()
	f.key, f.open = restricted, open

	cfg := config.Default()
	cfg.Providers = map[string]config.Provider{
		"openai":    {BaseURL: upstream("openai"), APIKey: "sk-server-openai"},
		"anthropic": {BaseURL: upstream("anthropic"), APIKey: "sk-ant-server"},
		"groq":      {BaseURL: upstream("groq")},
	}
	cfg.Keys = []config.Key{{Name: "team", Hash: h1, Providers: []string{"openai", "anthropic"}}, {Name: "open", Hash: h2}}
	if mutate != nil {
		mutate(cfg)
	}
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	New(func() *snapshot.Snapshot { return snap }, proxy.NewForwarder(proxy.NewPool()), func(e event.Event) {
		f.mu.Lock()
		f.events = append(f.events, e)
		f.mu.Unlock()
	}, opts...).Register(mux, "/", AgentProxyRoutes)
	f.gw = httptest.NewServer(mux)
	t.Cleanup(f.gw.Close)
	return f
}

func (f *fixture) do(method, path, key, body string, hdr ...string) (*http.Response, string) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.gw.URL+path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

func (f *fixture) last() seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hits) == 0 {
		f.t.Fatal("no upstream hit")
	}
	return f.hits[len(f.hits)-1]
}

func TestPassthroughDefaultProvider(t *testing.T) {
	f := newFixture(t, nil)
	res, body := f.do("POST", "/v1/chat/completions", "sk-client", `{"model":"gpt-4o-mini"}`)
	got := f.last()
	if res.StatusCode != 200 || body != `{"ok":"openai"}` || res.Header.Get(proxy.ProviderHeader) != "openai" {
		t.Fatalf("status=%d body=%s", res.StatusCode, body)
	}
	if got.path != "/v1/chat/completions" || got.auth != "Bearer sk-client" || got.body != `{"model":"gpt-4o-mini"}` {
		t.Errorf("upstream saw %+v", got)
	}
}

func TestManagedKeyUsesServerKeyAndRestrictions(t *testing.T) {
	f := newFixture(t, nil)
	if res, _ := f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`); res.StatusCode != 200 || f.last().auth != "Bearer sk-server-openai" {
		t.Fatalf("managed key: %d %+v", res.StatusCode, f.last())
	}
	res, body := f.do("POST", "/v1/chat/completions", f.key, `{"model":"groq:llama"}`)
	if res.StatusCode != 403 || !strings.Contains(body, "may not use provider groq") {
		t.Errorf("restricted key: %d %s", res.StatusCode, body)
	}
	res, body = f.do("POST", "/v1/chat/completions", f.open, `{"model":"groq:llama"}`)
	if res.StatusCode != 503 || !strings.Contains(body, "no server-side API key") {
		t.Errorf("missing server key: %d %s", res.StatusCode, body)
	}
	if res, _ := f.do("POST", "/v1/chat/completions", "pg_forged", `{}`); res.StatusCode != 401 {
		t.Errorf("forged pg_ key: %d", res.StatusCode)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events[0].Key != "team" || f.events[0].Provider != "openai" || f.events[0].Status != 200 {
		t.Errorf("event = %+v", f.events[0])
	}
}

func TestMissingKeyErrorShapes(t *testing.T) {
	f := newFixture(t, nil)
	res, body := f.do("POST", "/v1/chat/completions", "", `{}`)
	var oa struct {
		Error struct{ Type, Message string }
	}
	if res.StatusCode != 401 || json.Unmarshal([]byte(body), &oa) != nil || oa.Error.Type != "authentication_error" {
		t.Errorf("openai shape: %d %s", res.StatusCode, body)
	}
	res, body = f.do("POST", "/v1/messages", "", `{}`)
	var an struct {
		Type  string
		Error struct{ Type string }
	}
	if res.StatusCode != 401 || json.Unmarshal([]byte(body), &an) != nil || an.Type != "error" || an.Error.Type != "authentication_error" {
		t.Errorf("anthropic shape: %d %s", res.StatusCode, body)
	}
}

func TestRoutingOrder(t *testing.T) {
	f := newFixture(t, nil)
	cases := []struct {
		name, key, body, provider, sentBody string
		hdr                                 []string
	}{
		{"model prefix", "sk-c", `{"model":"groq:llama-3.3"}`, "groq", `{"model":"llama-3.3"}`, nil},
		{"header", "sk-c", `{"model":"llama"}`, "groq", `{"model":"llama"}`, []string{ProviderHeader, "groq"}},
		{"header + same prefix", "sk-c", `{"model":"groq:x"}`, "groq", `{"model":"x"}`, []string{ProviderHeader, "groq"}},
		{"key prefix", "gsk_abc", `{"model":"llama"}`, "groq", `{"model":"llama"}`, nil},
		{"anthropic key via openai sdk", "sk-ant-x", `{"model":"claude"}`, "anthropic", `{"model":"claude"}`, nil},
		{"unknown prefix stays", "sk-c", `{"model":"llama3:8b"}`, "openai", `{"model":"llama3:8b"}`, nil},
	}
	for _, c := range cases {
		res, _ := f.do("POST", "/v1/chat/completions", c.key, c.body, c.hdr...)
		got := f.last()
		if res.StatusCode != 200 || got.provider != c.provider || got.body != c.sentBody {
			t.Errorf("%s: status=%d upstream=%s body=%s", c.name, res.StatusCode, got.provider, got.body)
		}
	}
	if res, body := f.do("POST", "/v1/chat/completions", "sk-c", `{}`, ProviderHeader, "nope"); res.StatusCode != 400 || !strings.Contains(body, "unknown provider") {
		t.Errorf("unknown header provider: %d %s", res.StatusCode, body)
	}
}

func TestAnthropicRoutes(t *testing.T) {
	f := newFixture(t, nil)
	res, _ := f.do("POST", "/v1/messages?beta=true", "", `{"model":"claude"}`, "X-Api-Key", "sk-ant-client")
	got := f.last()
	if res.StatusCode != 200 || got.provider != "anthropic" || got.apiKey != "sk-ant-client" || got.auth != "" || got.version == "" {
		t.Fatalf("messages: %d %+v", res.StatusCode, got)
	}
	res, body := f.do("POST", "/v1/messages/count_tokens", "sk-c", `{"model":"groq:llama"}`)
	if res.StatusCode != 400 || !strings.Contains(body, "cannot serve /v1/messages/count_tokens") {
		t.Errorf("incompatible provider: %d %s", res.StatusCode, body)
	}
}

func TestDefaultAnthropicServesOpenAIRoutes(t *testing.T) {
	f := newFixture(t, func(c *config.Config) { c.DefaultProvider = "anthropic" })
	res, _ := f.do("POST", "/v1/chat/completions", f.open, `{"model":"claude"}`)
	got := f.last()
	if res.StatusCode != 200 || got.provider != "anthropic" || got.path != "/v1/chat/completions" || got.auth != "Bearer sk-ant-server" {
		t.Errorf("openai-compat on anthropic: %d %+v", res.StatusCode, got)
	}
	if res, _ := f.do("POST", "/v1/messages", f.open, `{"model":"claude"}`); res.StatusCode != 200 || f.last().apiKey != "sk-ant-server" {
		t.Errorf("native messages: %d %+v", res.StatusCode, f.last())
	}
}

func TestModelsBodyLimitAndUpstreamDown(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		c.Server.MaxBodyBytes = 1024
		c.Providers["mistral"] = config.Provider{BaseURL: "http://127.0.0.1:1/v1"}
	})
	if res, _ := f.do("GET", "/v1/models", "sk-c", ""); res.StatusCode != 200 || f.last().path != "/v1/models" {
		t.Errorf("models: %d", res.StatusCode)
	}
	if res, _ := f.do("POST", "/v1/chat/completions", "sk-c", `{"x":"`+strings.Repeat("a", 2000)+`"}`); res.StatusCode != 413 {
		t.Errorf("oversized body: %d", res.StatusCode)
	}
	res, body := f.do("POST", "/v1/chat/completions", "sk-c", `{"model":"mistral:small"}`)
	if res.StatusCode != 502 || !strings.Contains(body, "unreachable") {
		t.Errorf("upstream down: %d %s", res.StatusCode, body)
	}
	if res, _ := f.do("POST", "/v1/chat/completions", "sk-c", `not json`); res.StatusCode != 200 || f.last().body != "not json" {
		t.Errorf("non-JSON bodies are passed through for the provider to judge: %d", res.StatusCode)
	}
}

func TestRejectionsAreObserved(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		c.Server.MaxBodyBytes = 1024
		c.Providers["mistral"] = config.Provider{BaseURL: "http://127.0.0.1:1/v1"}
	})
	f.do("POST", "/v1/chat/completions", "", `{}`)                                        // 401
	f.do("POST", "/v1/chat/completions", f.key, `{"model":"groq:x"}`)                     // 403
	f.do("POST", "/v1/chat/completions", f.open, `{"model":"groq:x"}`)                    // 503
	f.do("POST", "/v1/chat/completions", "sk-c", `{"model":"mistral:x"}`)                 // 502
	f.do("POST", "/v1/messages/count_tokens", "sk-c", `{"model":"groq:x"}`)               // 400 incompatible
	f.do("POST", "/v1/chat/completions", "sk-c", `{}`, ProviderHeader, "nope")            // 400 unknown
	f.do("POST", "/v1/chat/completions", "sk-c", `{"x":"`+strings.Repeat("a", 2000)+`"}`) // 413
	f.mu.Lock()
	defer f.mu.Unlock()
	want := []int{401, 403, 503, 502, 400, 400, 413}
	if len(f.events) != len(want) {
		t.Fatalf("events = %d, want %d: %+v", len(f.events), len(want), f.events)
	}
	for i, e := range f.events {
		if e.Status != want[i] || e.Err == nil {
			t.Errorf("event %d = %+v, want status %d with error", i, e, want[i])
		}
	}
	if f.events[1].Key != "team" || f.events[1].Provider != "groq" || f.events[1].Model != "x" {
		t.Errorf("403 event lacks context: %+v", f.events[1])
	}
}

func TestClientCancelIsNot502(t *testing.T) {
	hang := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	t.Cleanup(func() { close(hang); slow.Close() })
	f := newFixture(t, func(c *config.Config) {
		c.Providers["mistral"] = config.Provider{BaseURL: slow.URL + "/v1"} // never answers
	})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", f.gw.URL+"/v1/chat/completions", strings.NewReader(`{"model":"mistral:x"}`))
	req.Header.Set("Authorization", "Bearer sk-c")
	if _, err := http.DefaultClient.Do(req); err == nil {
		t.Fatal("expected the client to give up")
	}
	waitEvents(t, f, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.events[0]; e.Status != StatusClientClosed || e.Err == nil || e.Err.Error() != "client closed request" {
		t.Errorf("event = %+v", e)
	}
}

func waitEvents(t *testing.T, f *fixture, n int) {
	t.Helper()
	for i := 0; i < 200; i++ {
		f.mu.Lock()
		got := len(f.events)
		f.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected %d events", n)
}
