// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package answer

import (
	"slices"
	"strings"
	"testing"
)

func TestFormatOf(t *testing.T) {
	for path, want := range map[string]Format{"/v1/chat/completions": Chat, "/v1/completions": Completions,
		"/v1/responses": Responses, "/v1/messages": Anthropic} {
		if f, ok := FormatOf(path); !ok || f != want {
			t.Errorf("%s: %v %v", path, f, ok)
		}
	}
	for _, path := range []string{"/v1/embeddings", "/v1/models", "/v1/messages/count_tokens"} {
		if _, ok := FormatOf(path); ok {
			t.Errorf("%s has no model text", path)
		}
	}
}

func TestStrings(t *testing.T) {
	got := Strings([]byte(`{"content":[{"type":"text","text":"hi"},{"type":"tool_use","input":{"command":"ls -la","n":3}}]}`))
	if !slices.Contains(got, "hi") || !slices.Contains(got, "ls -la") {
		t.Errorf("%q", got)
	}
	if Strings([]byte("not json")) != nil {
		t.Error("not JSON")
	}
}

// feed runs events through a stream and joins the fragments per channel.
func feed(t *testing.T, f Format, events ...string) (*Stream, map[string]string) {
	t.Helper()
	s, got := NewStream(f), map[string]string{}
	for _, ev := range events {
		// Split each event in two to cross chunk boundaries.
		mid := len(ev) / 2
		for _, part := range []string{ev[:mid], ev[mid:]} {
			if err := s.Feed([]byte(part), func(ch, text string) { got[ch] += text }); err != nil {
				t.Fatal(err)
			}
		}
	}
	return s, got
}

func TestStreams(t *testing.T) {
	s, got := feed(t, Chat,
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hel\"}}]}\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"lo\"}}]}\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":1,\"function\":{\"arguments\":\"{\\\"a\\\":\"}}]}}]}\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":1,\"function\":{\"arguments\":\"1}\"}}]}}]}\n\n",
		"data: [DONE]\n\n")
	if got["t0"] != "Hello" || got["c0.1"] != `{"a":1}` || !s.Tool || s.Text != 5 {
		t.Errorf("chat: %q tool=%v text=%d", got, s.Tool, s.Text)
	}
	s, got = feed(t, Anthropic,
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok \"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"secret plan\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"input\":{}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"x\\\"\"}}\n\n")
	if got["b0"] != "ok " || got["b1"] != `{"x"` || !s.Tool || strings.Contains(got["b0"], "secret") {
		t.Errorf("anthropic: %q tool=%v", got, s.Tool)
	}
	s, got = feed(t, Responses,
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"delta\":\"Hi\"}\n\n",
		"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"type\":\"function_call\"}}\n\n",
		"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"output_index\":1,\"delta\":\"{}\"}\n\n",
		"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":2,\"item\":{\"type\":\"local_shell_call\",\"action\":{\"command\":[\"ls\"]}}}\n\n")
	if got["o0.0"] != "Hi" || got["o1"] != "{}" || !strings.Contains(got[""], "ls") || !s.Tool || s.Text != 2 {
		t.Errorf("responses: %q tool=%v", got, s.Tool)
	}
	s, got = feed(t, Completions, "data: {\"choices\":[{\"index\":0,\"text\":\"abc\"}]}\n\n")
	if got["t0"] != "abc" || s.Tool {
		t.Errorf("completions: %q", got)
	}
}
