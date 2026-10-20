// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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

// scripted is an upstream that answers with a fixed body and records
// what it received.
type scripted struct {
	mu          sync.Mutex
	status      int
	contentType string
	body        string
	path, query string
	header      http.Header
	got         string
}

func (s *scripted) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path, s.query, s.header, s.got = r.URL.Path, r.URL.RawQuery, r.Header.Clone(), string(b)
	w.Header().Set("Content-Type", s.contentType)
	if s.status != 0 {
		w.WriteHeader(s.status)
	}
	_, _ = io.WriteString(w, s.body)
}

func (s *scripted) sent(t *testing.T) map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal([]byte(s.got), &m); err != nil {
		t.Fatalf("upstream body not JSON: %s", s.got)
	}
	return m
}

// xgw is a gateway in front of one scripted upstream per provider.
type xgw struct {
	url, key string
	ups      map[string]*scripted
	mu       sync.Mutex
	events   []event.Event
}

func newXGW(t *testing.T, providers map[string]config.Provider, models map[string]config.Model) *xgw {
	t.Helper()
	g := &xgw{ups: map[string]*scripted{}}
	cfg := config.Default()
	for name, p := range providers {
		up := &scripted{contentType: "application/json"}
		srv := httptest.NewServer(up)
		t.Cleanup(srv.Close)
		g.ups[name] = up
		p.BaseURL, p.APIKey = srv.URL+"/v1", "server-"+name
		cfg.Providers[name] = p
	}
	cfg.Models = models
	key, hash, _ := auth.Generate()
	g.key, cfg.Keys = key, []config.Key{{Name: "team", Hash: hash}}
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	New(func() *snapshot.Snapshot { return snap }, proxy.NewForwarder(proxy.NewPool()), func(e event.Event) {
		g.mu.Lock()
		g.events = append(g.events, e)
		g.mu.Unlock()
	}).Register(mux, "", AgentProxyRoutes)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	g.url = srv.URL
	return g
}

func (g *xgw) post(t *testing.T, path, body string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", g.url+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+g.key)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

func (g *xgw) lastEvent() event.Event {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.events[len(g.events)-1]
}

// sseEvents splits a stream into "name data" pairs.
func sseEvents(body string) []string {
	var out []string
	name := ""
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			name = v
		} else if v, ok := strings.CutPrefix(line, "data: "); ok {
			out = append(out, strings.TrimSpace(name+" "+v))
			name = ""
		}
	}
	return out
}

const anthropicReq = `{"model":"openai:gpt-4o","max_tokens":100,"system":"Be terse.",
	"tools":[{"name":"get_weather","description":"Weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}}],
	"messages":[{"role":"user","content":"Weather in Berlin?"}]}`

func TestAnthropicClientToOpenAI(t *testing.T) {
	g := newXGW(t, map[string]config.Provider{"openai": {}}, nil)
	up := g.ups["openai"]
	up.body = `{"id":"chatcmpl-1","model":"gpt-4o-2024","choices":[{"index":0,"finish_reason":"tool_calls",
		"message":{"role":"assistant","content":"Checking.","tool_calls":[{"id":"call_1","type":"function",
		"function":{"name":"get_weather","arguments":"{\"city\":\"Berlin\"}"}}]}}],
		"usage":{"prompt_tokens":50,"completion_tokens":12,"prompt_tokens_details":{"cached_tokens":20}}}`
	res, body := g.post(t, "/v1/messages", anthropicReq, "Anthropic-Version", "2023-06-01")
	var msg struct {
		StopReason string `json:"stop_reason"`
		Content    []map[string]any
		Usage      map[string]float64
	}
	_ = json.Unmarshal([]byte(body), &msg)
	if res.StatusCode != 200 || len(msg.Content) != 2 || msg.Content[1]["type"] != "tool_use" ||
		msg.Content[1]["input"].(map[string]any)["city"] != "Berlin" || msg.StopReason != "tool_use" ||
		msg.Usage["input_tokens"] != 30 || msg.Usage["cache_read_input_tokens"] != 20 {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	sent := up.sent(t)
	if up.path != "/v1/chat/completions" || sent["model"] != "gpt-4o" || up.header.Get("Authorization") != "Bearer server-openai" ||
		up.header.Get("Anthropic-Version") != "" || len(sent["tools"].([]any)) != 1 {
		t.Errorf("upstream got %s %v %s", up.path, up.header, up.got)
	}
	e := g.lastEvent()
	if u := e.Usage(); e.Status != 200 || u.Input != 30 || u.Output != 12 || u.CacheRead != 20 || u.Model != "gpt-4o-2024" {
		t.Errorf("event %+v usage %+v", e, u)
	}
}

func TestAnthropicClientToOpenAIStream(t *testing.T) {
	g := newXGW(t, map[string]config.Provider{"openai": {}}, nil)
	up := g.ups["openai"]
	up.contentType = "text/event-stream"
	up.body = strings.Join([]string{
		`data: {"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
		`data: {"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"Hel"}}]}`,
		`data: {"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"lo"}}]}`,
		`data: {"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_9","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
		`data: {"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]}}]}`,
		`data: {"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Berlin\"}"}}]}}]}`,
		`data: {"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: {"id":"c1","model":"gpt-4o","choices":[],"usage":{"prompt_tokens":40,"completion_tokens":9}}`,
		`data: [DONE]`, ``}, "\n\n")
	res, body := g.post(t, "/v1/messages", strings.Replace(anthropicReq, `"max_tokens"`, `"stream":true,"max_tokens"`, 1))
	evs := sseEvents(body)
	names := make([]string, len(evs))
	for i, e := range evs {
		names[i], _, _ = strings.Cut(e, " ")
	}
	want := "message_start content_block_start content_block_delta content_block_delta content_block_stop " +
		"content_block_start content_block_delta content_block_delta content_block_stop message_delta message_stop"
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || strings.Join(names, " ") != want {
		t.Fatalf("%d %v\n%s", res.StatusCode, names, body)
	}
	if !strings.Contains(evs[2], `"text":"Hel"`) || !strings.Contains(evs[5], `"id":"call_9"`) ||
		!strings.Contains(evs[9], `"stop_reason":"tool_use"`) || !strings.Contains(evs[9], `"output_tokens":9`) {
		t.Errorf("events:\n%s", strings.Join(evs, "\n"))
	}
	if so := up.sent(t)["stream_options"]; so == nil || so.(map[string]any)["include_usage"] != true {
		t.Errorf("stream must ask for usage: %s", up.got)
	}
	if u := g.lastEvent().Usage(); u.Input != 40 || u.Output != 9 {
		t.Errorf("usage %+v", u)
	}
}
