// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// echoUpstream answers an OpenAI chat request with its last message,
// as JSON or as a stream of 1–3 byte deltas; seen records what it got.
func echoUpstream(t *testing.T, seen *[]string, mu *sync.Mutex) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &req); err != nil || len(req.Messages) == 0 {
			http.Error(w, "bad request", 400)
			return
		}
		text := "You wrote: " + req.Messages[len(req.Messages)-1].Content
		mu.Lock()
		*seen = append(*seen, text)
		mu.Unlock()
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			out, _ := json.Marshal(map[string]any{"id": "c", "object": "chat.completion", "model": "m",
				"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
					"message": map[string]any{"role": "assistant", "content": text}}}})
			_, _ = w.Write(out)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for i, n := 0, 1; i < len(text); i, n = i+n, n%3+1 {
			piece, _ := json.Marshal(text[i:min(i+n, len(text))])
			fmt.Fprintf(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%s}}]}\n\n", piece)
			w.(http.Flusher).Flush()
		}
		fmt.Fprint(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func TestRedactRestoresAnswers(t *testing.T) {
	var (
		seen []string
		mu   sync.Mutex
	)
	url := echoUpstream(t, &seen, &mu)
	f := newFixture(t, func(c *config.Config) {
		c.Providers["echo"] = config.Provider{Type: "openai-compatible", BaseURL: url, APIKey: "x", Timeout: config.Duration(10 * time.Second)}
		c.Guardrails = config.Guardrails{Rules: config.GuardRules{"pii": {"action": "redact"}}}
	})
	msg := `Mail ana@firma.de, call +49 30 12345678, again ana@firma.de`
	for _, tc := range []struct{ name, path, body string }{
		{"openai json", "/v1/chat/completions", `{"model":"echo:m","messages":[{"role":"user","content":"` + msg + `"}]}`},
		{"openai stream", "/v1/chat/completions", `{"model":"echo:m","stream":true,"messages":[{"role":"user","content":"` + msg + `"}]}`},
		{"anthropic json", "/v1/messages", `{"model":"echo:m","max_tokens":50,"messages":[{"role":"user","content":"` + msg + `"}]}`},
		{"anthropic stream", "/v1/messages", `{"model":"echo:m","max_tokens":50,"stream":true,"messages":[{"role":"user","content":"` + msg + `"}]}`},
	} {
		res, body := f.do("POST", tc.path, "sk-c", tc.body, "anthropic-version", "2023-06-01")
		mu.Lock()
		if len(seen) == 0 {
			mu.Unlock()
			f.mu.Lock()
			e := f.events[len(f.events)-1]
			f.mu.Unlock()
			t.Fatalf("%s: no upstream call: %d %s (%v)", tc.name, res.StatusCode, body, e.Err)
		}
		upstream := seen[len(seen)-1]
		mu.Unlock()
		if want := "You wrote: Mail [[EMAIL_001]], call [[PHONE_001]], again [[EMAIL_001]]"; upstream != want {
			t.Errorf("%s: provider saw %q", tc.name, upstream)
		}
		if res.StatusCode != 200 || strings.Contains(body, "[[") || answerText(t, body) != "You wrote: "+msg {
			t.Errorf("%s: %d %q\n%s", tc.name, res.StatusCode, answerText(t, body), body)
		}
		if g := f.lastGuard(); g != "pii: redacted email×2; pii: redacted phone" {
			t.Errorf("%s: guard %q", tc.name, g)
		}
	}
}

// answerText joins the text of an answer in any of the formats above.
func answerText(t *testing.T, body string) string {
	var out strings.Builder
	add := func(data string) {
		var v struct {
			Choices []struct {
				Message struct{ Content string } `json:"message"`
				Delta   struct{ Content string } `json:"delta"`
			} `json:"choices"`
			Content []struct{ Text string } `json:"content"`
			Delta   struct{ Text string }   `json:"delta"`
		}
		if json.Unmarshal([]byte(data), &v) != nil {
			return
		}
		for _, c := range v.Choices {
			out.WriteString(c.Message.Content + c.Delta.Content)
		}
		for _, c := range v.Content {
			out.WriteString(c.Text)
		}
		out.WriteString(v.Delta.Text)
	}
	if !strings.Contains(body, "data: ") {
		add(body)
		return out.String()
	}
	for _, line := range strings.Split(body, "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			add(data)
		}
	}
	return out.String()
}
