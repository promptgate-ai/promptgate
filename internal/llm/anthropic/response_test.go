// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestEncodeResponse(t *testing.T) {
	b, err := Client{}.EncodeResponse(&llm.Response{ID: "msg_1", Model: "gpt", Stop: llm.StopToolUse,
		Parts: []llm.Part{{Type: llm.PartText, Text: "hi"}, {Type: llm.PartToolCall, ID: "t1", Name: "f", Args: []byte(`{"a":1}`)},
			{Type: llm.PartToolCall, Name: "g", Args: []byte(`not json`)}},
		Usage: usage.Usage{Input: 10, Output: 5, CacheRead: 3, CacheWrite: 2}})
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID, Type, Role, Model string
		StopReason            string  `json:"stop_reason"`
		StopSequence          *string `json:"stop_sequence"`
		Content               []map[string]any
		Usage                 map[string]float64
	}
	_ = json.Unmarshal(b, &m)
	if m.ID != "msg_1" || m.Type != "message" || m.Role != "assistant" || m.Model != "gpt" || m.StopReason != "tool_use" ||
		m.StopSequence != nil || len(m.Content) != 3 || m.Content[0]["text"] != "hi" || m.Content[1]["id"] != "t1" ||
		m.Content[1]["input"].(map[string]any)["a"] != 1.0 || !strings.HasPrefix(m.Content[2]["id"].(string), "toolu_") ||
		len(m.Content[2]["input"].(map[string]any)) != 0 {
		t.Errorf("%s", b)
	}
	if m.Usage["input_tokens"] != 10 || m.Usage["output_tokens"] != 5 || m.Usage["cache_read_input_tokens"] != 3 ||
		m.Usage["cache_creation_input_tokens"] != 2 {
		t.Errorf("usage %v", m.Usage)
	}
	b, _ = Client{}.EncodeResponse(&llm.Response{})
	if !strings.Contains(string(b), `"id":"msg_`) || !strings.Contains(string(b), `"content":[]`) ||
		!strings.Contains(string(b), `"stop_reason":"end_turn"`) {
		t.Errorf("empty: %s", b)
	}
}

func TestStopReasons(t *testing.T) {
	for s, want := range map[llm.StopReason]string{llm.StopEnd: "end_turn", llm.StopMaxTokens: "max_tokens",
		llm.StopToolUse: "tool_use", llm.StopSequence: "stop_sequence", llm.StopRefusal: "refusal"} {
		if got := *stopReason(s); got != want {
			t.Errorf("%d → %s, want %s", s, got, want)
		}
	}
}

func TestErrors(t *testing.T) {
	for status, want := range map[int]string{401: "authentication_error", 403: "permission_error", 404: "not_found_error",
		413: "request_too_large", 400: "invalid_request_error", 422: "invalid_request_error", 429: "rate_limit_error",
		402: "billing_error", 529: "overloaded_error", 500: "api_error", 502: "api_error"} {
		if got := ErrorType(status); got != want {
			t.Errorf("%d → %s, want %s", status, got, want)
		}
	}
	b := Client{}.EncodeError(429, `slow "down"`)
	var e struct {
		Type  string
		Error struct{ Type, Message string }
	}
	if err := json.Unmarshal(b, &e); err != nil || e.Type != "error" || e.Error.Type != "rate_limit_error" ||
		e.Error.Message != `slow "down"` || b[len(b)-1] != '\n' {
		t.Errorf("%s %v", b, err)
	}
}
