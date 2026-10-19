// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// nerUpstream is an OpenAI-format model that reports "Ana Schmidt";
// fail makes it answer 503.
func nerUpstream(t *testing.T, calls *atomic.Int32, fail *atomic.Bool) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer sk-ner" || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "bad auth or path", 401)
			return
		}
		if fail.Load() {
			w.WriteHeader(503)
			_, _ = io.WriteString(w, `{"error":{"message":"overloaded"}}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Model          string          `json:"model"`
			ResponseFormat json.RawMessage `json:"response_format"`
		}
		_ = json.Unmarshal(b, &req)
		answer := `{"entities":[]}`
		if strings.Contains(string(b), "Ana Schmidt") && req.Model == "ner-1" && len(req.ResponseFormat) > 0 {
			answer = `{"entities":[{"kind":"person_name","text":"Ana Schmidt"}]}`
		}
		out, _ := json.Marshal(map[string]any{"id": "n", "object": "chat.completion", "model": "ner-1",
			"choices": []any{map[string]any{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": answer}}}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func TestContextualPIIThroughGateway(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	url := nerUpstream(t, &calls, &fail)
	f := newFixture(t, func(c *config.Config) {
		c.Providers["ner"] = config.Provider{Type: "openai-compatible", BaseURL: url, APIKey: "sk-ner", Timeout: config.Duration(5 * time.Second)}
		c.Guardrails = config.Guardrails{Rules: config.GuardRules{"pii_contextual": {"provider": "ner", "model": "ner-1", "on_error": "block"}}}
	})
	msg := `{"model":"gpt-4o","messages":[{"role":"user","content":"Draft a reply to Ana Schmidt about the order (gateway e2e)."}]}`
	if res, body := f.do("POST", "/v1/chat/completions", "sk-c", msg); res.StatusCode != 200 {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	if got := f.last().body; !strings.Contains(got, "Draft a reply to [PERSON_NAME] about") || calls.Load() != 1 {
		t.Errorf("upstream got %s after %d model calls", got, calls.Load())
	}
	if g := f.lastGuard(); g != "pii_contextual: masked person_name" {
		t.Errorf("guard %q", g)
	}
	// A model that fails, with on_error: block, refuses new content.
	fail.Store(true)
	res, body := f.do("POST", "/v1/chat/completions", "sk-c",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"Something new for the model to check (gateway e2e)."}]}`)
	if res.StatusCode != 422 || !strings.Contains(body, "provider ner answered 503: overloaded") {
		t.Errorf("failing model: %d %s", res.StatusCode, body)
	}
}
