// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package usage

import (
	"bytes"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
)

// feed writes body in small, uneven chunks to exercise line splitting.
func feed(t *Tap, body string) Usage {
	for len(body) > 0 {
		n := min(len(body), 7)
		_, _ = t.Write([]byte(body[:n]))
		body = body[n:]
	}
	return t.Usage()
}

func TestBufferedShapes(t *testing.T) {
	cases := map[string]Usage{
		`{"model":"gpt-4o-mini-2024","usage":{"prompt_tokens":12,"completion_tokens":20}}`:                                                {Input: 12, Output: 20, Model: "gpt-4o-mini-2024"},
		`{"model":"claude-x","usage":{"input_tokens":5,"output_tokens":9,"cache_read_input_tokens":100,"cache_creation_input_tokens":7}}`: {Input: 5, Output: 9, CacheRead: 100, CacheWrite: 7, Model: "claude-x"},
		`{"object":"list","model":"text-embedding-3","usage":{"prompt_tokens":8,"total_tokens":8}}`:                                       {Input: 8, Model: "text-embedding-3"},
		`not json`: {},
	}
	for body, want := range cases {
		if got := feed(NewTap("application/json"), body); got != want {
			t.Errorf("%s\n got %+v\nwant %+v", body, got, want)
		}
	}
}

func TestStreams(t *testing.T) {
	anthropic := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-s\",\"usage\":{\"input_tokens\":25,\"cache_read_input_tokens\":3}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hi\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":15}}\n\n"
	responses := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"model\":\"gpt-5\"}}\n\n" +
		"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"gpt-5\",\"usage\":{\"input_tokens\":40,\"output_tokens\":60}}}\r\n\r\n"
	cases := map[string]Usage{
		anthropic:                     {Input: 25, Output: 15, CacheRead: 3, Model: "claude-s"},
		responses:                     {Input: 40, Output: 60, Model: "gpt-5"},
		"data: [DONE]\n\n: comment\n": {},
	}
	for body, want := range cases {
		if got := feed(NewTap("text/event-stream; charset=utf-8"), body); got != want {
			t.Errorf("stream\n got %+v\nwant %+v", got, want)
		}
	}
}

func TestMockProviderStreams(t *testing.T) {
	srv := httptest.NewServer(mockllm.New(mockllm.Options{Chunks: 50}))
	defer srv.Close()
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		res, err := srv.Client().Post(srv.URL+path, "application/json", strings.NewReader(`{"stream":true}`))
		if err != nil {
			t.Fatal(err)
		}
		tap := NewTap(res.Header.Get("Content-Type"))
		_, _ = io.Copy(tap, res.Body)
		res.Body.Close()
		u := tap.Usage()
		if u.Input != mockllm.PromptTokens || u.Output != mockllm.CompletionTokens || u.Model != mockllm.Model {
			t.Errorf("%s: usage %+v", path, u)
		}
		if u.Total() != mockllm.PromptTokens+mockllm.CompletionTokens {
			t.Errorf("total = %d", u.Total())
		}
	}
}

func TestOversizedBodyIsIgnored(t *testing.T) {
	tap := NewTap("application/json")
	big := bytes.Repeat([]byte("x"), maxBuffered+1)
	if n, err := tap.Write(big); n != len(big) || err != nil {
		t.Fatal("Write must accept everything")
	}
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":1}}`))
	if u := tap.Usage(); u != (Usage{}) {
		t.Errorf("oversized body must not be parsed: %+v", u)
	}
}

func BenchmarkStreamTap(b *testing.B) {
	chunk := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"lorem \"}}]}\n\n")
	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	tap := NewTap("text/event-stream")
	for b.Loop() {
		_, _ = tap.Write(chunk)
	}
}
