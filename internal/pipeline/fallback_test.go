// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// chain is a gateway whose upstreams answer with a status set per test.
type chain struct {
	t      *testing.T
	gw     *httptest.Server
	key    string // pg_ key allowed everywhere
	mu     sync.Mutex
	status map[string]int    // provider → status; 0 = 200, -1 = unreachable
	got    map[string]string // provider → last body received
	events []event.Event
}

func newChain(t *testing.T, mutate func(*config.Config), opts ...Option) *chain {
	t.Helper()
	c := &chain{t: t, status: map[string]int{}, got: map[string]string{}}
	cfg := config.Default()
	for _, name := range []string{"anthropic", "openai", "groq"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			c.mu.Lock()
			c.got[name], c.status[name+"#hits"] = string(b), c.status[name+"#hits"]+1
			c.got[name+"#traceparent"] = r.Header.Get("traceparent")
			code := c.status[name]
			c.mu.Unlock()
			if code == 0 {
				code = 200
			}
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"from":"`+name+`","status":`+strconv.Itoa(code)+`}`)
		}))
		t.Cleanup(srv.Close)
		cfg.Providers[name] = config.Provider{BaseURL: srv.URL + "/v1", APIKey: "server-" + name}
	}
	key, hash, _ := auth.Generate()
	c.key, cfg.Keys = key, []config.Key{{Name: "team", Hash: hash}}
	cfg.Models = map[string]config.Model{
		"smart": {Provider: "anthropic", Model: "claude", System: "Think.", Fallbacks: []string{"openai:gpt-4o", "fast"}},
		"fast":  {Provider: "groq", Model: "llama", System: "Be brief.", Params: map[string]any{"temperature": 0.1}},
	}
	if mutate != nil {
		mutate(cfg)
	}
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	New(func() *snapshot.Snapshot { return snap }, proxy.NewForwarder(proxy.NewPool()), func(e event.Event) {
		c.mu.Lock()
		c.events = append(c.events, e)
		c.mu.Unlock()
	}, opts...).Register(mux, "", AgentProxyRoutes)
	c.gw = httptest.NewServer(mux)
	t.Cleanup(c.gw.Close)
	return c
}

func (c *chain) set(status map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range status {
		c.status[k] = v
	}
}

// ask sends a chat request for model with key and returns status, body and
// the logged event.
func (c *chain) ask(key, model string) (int, string, event.Event) {
	c.t.Helper()
	req, _ := http.NewRequest("POST", c.gw.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	return res.StatusCode, string(b), c.events[len(c.events)-1]
}

func (c *chain) sentTo(provider string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var m map[string]any
	_ = json.Unmarshal([]byte(c.got[provider]), &m)
	return m
}
