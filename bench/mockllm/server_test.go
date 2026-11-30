// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mockllm

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func do(t *testing.T, s *Server, method, path, body string) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec.Result()
}

func readAll(t *testing.T, r *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

func TestOpenAIBuffered(t *testing.T) {
	s := New(Options{Chunks: 3})
	res := do(t, s, http.MethodPost, "/v1/chat/completions", `{"model":"x","messages":[]}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var got struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(readAll(t, res)), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if want := strings.Repeat(Token, 3); got.Choices[0].Message.Content != want {
		t.Errorf("content = %q, want %q", got.Choices[0].Message.Content, want)
	}
	if got.Usage.TotalTokens != PromptTokens+CompletionTokens {
		t.Errorf("total_tokens = %d", got.Usage.TotalTokens)
	}
}

func TestOpenAIStream(t *testing.T) {
	for _, body := range []string{`{"stream":true}`, `{"stream": true}`} {
		res := do(t, New(Options{Chunks: 4}), http.MethodPost, "/v1/chat/completions", body)
		if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
			t.Fatalf("content-type = %q", ct)
		}
		out := readAll(t, res)
		// 4 content chunks + 1 finish chunk + [DONE].
		if n := strings.Count(out, "data: "); n != 6 {
			t.Errorf("data lines = %d, want 6", n)
		}
		if !strings.HasSuffix(out, "data: [DONE]\n\n") {
			t.Errorf("stream not terminated with [DONE]")
		}
	}
}

func TestAnthropicBufferedAndStream(t *testing.T) {
	s := New(Options{Chunks: 2})
	buffered := readAll(t, do(t, s, http.MethodPost, "/v1/messages", `{}`))
	if !strings.Contains(buffered, `"stop_reason":"end_turn"`) {
		t.Errorf("buffered body missing stop_reason: %s", buffered)
	}
	stream := readAll(t, do(t, s, http.MethodPost, "/v1/messages", `{"stream":true}`))
	order := []string{"message_start", "content_block_start", "content_block_delta",
		"content_block_stop", "message_delta", "message_stop"}
	pos := 0
	for _, ev := range order {
		i := strings.Index(stream[pos:], "event: "+ev)
		if i < 0 {
			t.Fatalf("event %q missing or out of order", ev)
		}
		pos += i
	}
	if n := strings.Count(stream, "event: content_block_delta"); n != 2 {
		t.Errorf("deltas = %d, want 2", n)
	}
}

func TestModelsAndHealth(t *testing.T) {
	s := New(DefaultOptions())
	if body := readAll(t, do(t, s, http.MethodGet, "/v1/models", "")); !strings.Contains(body, Model) {
		t.Errorf("models list missing %q", Model)
	}
	if res := do(t, s, http.MethodGet, "/healthz", ""); res.StatusCode != http.StatusNoContent {
		t.Errorf("healthz status = %d", res.StatusCode)
	}
}

func TestRejectsWrongMethod(t *testing.T) {
	if res := do(t, New(DefaultOptions()), http.MethodGet, "/v1/chat/completions", ""); res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", res.StatusCode)
	}
}

func TestFirstTokenDelay(t *testing.T) {
	s := New(Options{Chunks: 1, FirstTokenDelay: 30 * time.Millisecond})
	start := time.Now()
	do(t, s, http.MethodPost, "/v1/chat/completions", `{}`)
	if el := time.Since(start); el < 30*time.Millisecond {
		t.Errorf("elapsed %v, want >= 30ms", el)
	}
}

func TestChunksClampedToOne(t *testing.T) {
	if s := New(Options{Chunks: 0}); len(s.openAIChunks) != 2 {
		t.Errorf("chunks = %d, want 1 content + 1 finish", len(s.openAIChunks))
	}
}

func BenchmarkOpenAIBuffered(b *testing.B) {
	s := New(DefaultOptions())
	body := `{"model":"x"}`
	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	}
}

func TestResponses(t *testing.T) {
	s := New(DefaultOptions())
	res := do(t, s, http.MethodPost, "/v1/responses", `{"model":"m","input":"hi"}`)
	if body := readAll(t, res); res.StatusCode != http.StatusOK || !strings.Contains(body, `"output_text"`) {
		t.Errorf("%d %s", res.StatusCode, body)
	}
	if res := do(t, s, http.MethodPost, "/v1/responses", `{"stream":true}`); res.StatusCode != http.StatusBadRequest {
		t.Errorf("stream: %d", res.StatusCode)
	}
}
