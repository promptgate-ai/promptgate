// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// answerer serves the given chat answers in turn (OpenAI or Anthropic
// shape by path) and records the request bodies.
type answerer struct {
	gw      *httptest.Server
	mu      sync.Mutex
	answers []string
	bodies  []string
	events  []event.Event
}

func newAnswerer(t *testing.T, eps map[string]config.Endpoint, answers ...string) *answerer {
	return newAnswererWith(t, eps, nil, answers...)
}

func newAnswererWith(t *testing.T, eps map[string]config.Endpoint, mut func(*config.Config), answers ...string) *answerer {
	t.Helper()
	s := &answerer{answers: answers}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.bodies = append(s.bodies, string(b))
		a := s.answers[0]
		if len(s.answers) > 1 {
			s.answers = s.answers[1:]
		}
		s.mu.Unlock()
		if a == "500" {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"error":{"message":"boom"}}`)
			return
		}
		if a == "ECHO" { // answer with the last message the provider got
			var req struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(b, &req)
			a = "you said: " + req.Messages[len(req.Messages)-1].Content
		}
		text, _ := json.Marshal(a)
		if strings.Contains(string(b), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			if strings.HasSuffix(r.URL.Path, "/messages") {
				_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":"+string(text)+"}}\n\n")
				return
			}
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":"+string(text)+"}}]}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/messages") {
			_, _ = io.WriteString(w, `{"type":"message","content":[{"type":"text","text":`+string(text)+`}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"object":"chat.completion","choices":[{"message":{"role":"assistant","content":`+string(text)+`}}]}`)
	}))
	t.Cleanup(up.Close)
	cfg := config.Default()
	cfg.Providers = map[string]config.Provider{
		"openai":    {BaseURL: up.URL + "/v1", APIKey: "sk-o"},
		"anthropic": {BaseURL: up.URL + "/v1", APIKey: "sk-a"},
	}
	cfg.Endpoints = eps
	if mut != nil {
		mut(cfg)
	}
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	New(func() *snapshot.Snapshot { return snap }, proxy.NewForwarder(proxy.NewPool()), func(e event.Event) {
		s.mu.Lock()
		s.events = append(s.events, e)
		s.mu.Unlock()
	}).registerAll(mux)
	s.gw = httptest.NewServer(mux)
	t.Cleanup(s.gw.Close)
	return s
}

func (s *answerer) post(t *testing.T, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", s.gw.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-client")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

var summarySchema = map[string]any{
	"type": "object", "required": []any{"title", "priority"}, "additionalProperties": false,
	"properties": map[string]any{
		"title":    map[string]any{"type": "string"},
		"priority": map[string]any{"enum": []any{"low", "high"}},
	},
}

func TestOutputSchemaRetriesThenPasses(t *testing.T) {
	eps := map[string]config.Endpoint{"sum": {Model: "openai:gpt-4o-mini", Template: "Summarise: {{ text }}",
		Variables: map[string]config.Variable{"text": {}}, OutputSchema: summarySchema, OutputRetries: 1}}
	s := newAnswerer(t, eps, `{"title":"x","priority":"urgent"}`, "```json\n{\"title\":\"Login\",\"priority\":\"high\"}\n```")
	status, body := s.post(t, "/gw/sum", `{"variables":{"text":"login fails"}}`)
	if status != 200 || !strings.Contains(body, `\"priority\":\"high\"`) {
		t.Fatalf("%d %s", status, body)
	}
	if len(s.events) != 2 || s.events[0].Status != 502 || !strings.Contains(s.events[0].Err.Error(), "/priority: must be one of") ||
		s.events[1].Status != 200 || s.events[1].Err != nil {
		t.Errorf("attempts logged: %+v", s.events)
	}
	var sent struct {
		ResponseFormat struct {
			Type       string `json:"type"`
			JSONSchema struct {
				Name   string         `json:"name"`
				Schema map[string]any `json:"schema"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	_ = json.Unmarshal([]byte(s.bodies[0]), &sent)
	if sent.ResponseFormat.Type != "json_schema" || sent.ResponseFormat.JSONSchema.Name != "sum" ||
		sent.ResponseFormat.JSONSchema.Schema["additionalProperties"] != false {
		t.Errorf("response_format: %s", s.bodies[0])
	}
}

func TestOutputSchemaMismatchAndErrors(t *testing.T) {
	eps := map[string]config.Endpoint{
		"sum":  {Model: "openai:m", Template: "{{ t }}", Variables: map[string]config.Variable{"t": {}}, OutputSchema: summarySchema},
		"chat": {Model: "anthropic:c", OutputSchema: summarySchema},
	}
	s := newAnswerer(t, eps, "not json at all", "500", `{"title":"t","priority":"low"}`, `{"title":1}`)
	if status, body := s.post(t, "/gw/sum", `{"variables":{"t":"x"}}`); status != 502 ||
		!strings.Contains(body, "does not match the endpoint's output_schema: not valid JSON") {
		t.Errorf("no retries: %d %s", status, body)
	}
	if status, body := s.post(t, "/gw/sum", `{"variables":{"t":"x"}}`); status != 500 || !strings.Contains(body, "boom") {
		t.Errorf("provider errors pass unchecked: %d %s", status, body)
	}
	// Anthropic's format: text blocks are checked, no response_format sent.
	status, _ := s.post(t, "/v1/messages", `{"model":"endpoint:chat","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 || strings.Contains(s.bodies[len(s.bodies)-1], "response_format") {
		t.Errorf("anthropic: %d %s", status, s.bodies[len(s.bodies)-1])
	}
	if status, body := s.post(t, "/v1/messages", `{"model":"endpoint:chat","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`); status != 502 ||
		!strings.Contains(body, `"type":"error"`) || !strings.Contains(body, "/title: must be string") {
		t.Errorf("anthropic mismatch: %d %s", status, body)
	}
	if status, body := s.post(t, "/gw/sum", `{"variables":{"t":"x"},"stream":true}`); status != 400 || !strings.Contains(body, "does not stream") {
		t.Errorf("checked answers don't stream: %d %s", status, body)
	}
}

func TestInputSchemaFeedsTemplate(t *testing.T) {
	eps := map[string]config.Endpoint{"order": {Model: "openai:m", Template: "Order {{ id }}: {{ items }}",
		InputSchema: map[string]any{"type": "object", "required": []any{"id", "items"}, "properties": map[string]any{
			"id":    map[string]any{"type": "string", "pattern": "^O-[0-9]+$"},
			"items": map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "object"}},
		}}}}
	s := newAnswerer(t, eps, "ok")
	if status, body := s.post(t, "/gw/order", `{"variables":{"id":"X","items":[]}}`); status != 400 ||
		!strings.Contains(body, "/id: does not match") || !strings.Contains(body, "/items: needs at least 1 items") {
		t.Errorf("schema errors: %d %s", status, body)
	}
	if status, _ := s.post(t, "/gw/order", `{"variables":{"id":"O-7","items":[{"sku": "a", "n": 2}]}}`); status != 200 {
		t.Fatal(status)
	}
	if msgs := messagesOf(t, s.bodies[0]); msgs[0]["content"] != `Order O-7: [{"n":2,"sku":"a"}]` &&
		msgs[0]["content"] != `Order O-7: [{"sku":"a","n":2}]` {
		t.Errorf("rendered %v", msgs[0]["content"])
	}
}
