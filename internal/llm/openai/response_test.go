// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestDecodeResponse(t *testing.T) {
	r, err := Upstream{}.DecodeResponse([]byte(`{"id":"c1","model":"gpt","choices":[{"index":0,"finish_reason":"tool_calls",
		"message":{"role":"assistant","content":"hi","tool_calls":[{"id":"t1","type":"function","function":{"name":"f","arguments":"{\"x\":1}"}}]}}],
		"usage":{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":40}}}`))
	if err != nil || r.ID != "c1" || r.Model != "gpt" || len(r.Parts) != 2 || r.Parts[0].Text != "hi" ||
		r.Parts[1].Name != "f" || string(r.Parts[1].Args) != `{"x":1}` || r.Stop != llm.StopToolUse {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Usage != (usage.Usage{Input: 60, Output: 5, CacheRead: 40}) {
		t.Errorf("usage %+v", r.Usage)
	}
	r, _ = Upstream{}.DecodeResponse([]byte(`{"choices":[{"message":{"content":null,"refusal":"no"},"finish_reason":"content_filter"}]}`))
	if len(r.Parts) != 1 || r.Parts[0].Text != "no" || r.Stop != llm.StopRefusal || r.Usage != (usage.Usage{}) {
		t.Errorf("refusal %+v", r)
	}
	for _, body := range []string{`{"choices":[]}`, `{"choices":[{"delta":{}}]}`, `nope`} {
		if _, err := (Upstream{}).DecodeResponse([]byte(body)); err == nil {
			t.Errorf("%s: expected error", body)
		}
	}
}

func TestFinishReasons(t *testing.T) {
	for in, want := range map[string]llm.StopReason{"stop": llm.StopEnd, "length": llm.StopMaxTokens,
		"tool_calls": llm.StopToolUse, "function_call": llm.StopToolUse, "content_filter": llm.StopRefusal, "other": llm.StopEnd} {
		if got := fromFinish(&in); got != want {
			t.Errorf("%s: %d", in, got)
		}
	}
	if fromFinish(nil) != llm.StopEnd {
		t.Error("nil finish")
	}
	for s, want := range map[llm.StopReason]string{llm.StopEnd: "stop", llm.StopSequence: "stop", llm.StopMaxTokens: "length",
		llm.StopToolUse: "tool_calls", llm.StopRefusal: "content_filter"} {
		if got := *toFinish(s); got != want {
			t.Errorf("%d: %s", s, got)
		}
	}
}

type encoded struct {
	ID, Object, Model string
	Choices           []struct {
		Message struct {
			Content   *string
			ToolCalls []toolCall `json:"tool_calls"`
		}
		FinishReason string `json:"finish_reason"`
	}
	Usage chatUsage
}

func encodeResp(t *testing.T, r *llm.Response) (encoded, string) {
	t.Helper()
	b, err := Client{}.EncodeResponse(r)
	if err != nil {
		t.Fatal(err)
	}
	var e encoded
	_ = json.Unmarshal(b, &e)
	return e, string(b)
}

func TestEncodeResponse(t *testing.T) {
	e, raw := encodeResp(t, &llm.Response{Model: "g", Stop: llm.StopToolUse,
		Parts: []llm.Part{{Type: llm.PartToolCall, ID: "t", Name: "f", Args: json.RawMessage(`oops`)}},
		Usage: usage.Usage{Input: 10, Output: 3, CacheRead: 4, CacheWrite: 1}})
	m := e.Choices[0].Message
	if !strings.HasPrefix(e.ID, "chatcmpl-") || e.Object != "chat.completion" || e.Model != "g" ||
		m.Content != nil || !strings.Contains(raw, `"content":null`) ||
		len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Arguments != "{}" || e.Choices[0].FinishReason != "tool_calls" {
		t.Errorf("tool answer: %s", raw)
	}
	if e.Usage.PromptTokens != 15 || e.Usage.CompletionTokens != 3 || e.Usage.TotalTokens != 18 || e.Usage.PromptTokensDetails.CachedTokens != 4 {
		t.Errorf("usage: %s", raw)
	}
	e, raw = encodeResp(t, &llm.Response{ID: "x"})
	if e.ID != "x" || e.Choices[0].Message.Content == nil || *e.Choices[0].Message.Content != "" || strings.Contains(raw, "prompt_tokens_details") {
		t.Errorf("empty answer: %s", raw)
	}
}

func TestErrorHelpers(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusUnauthorized: "authentication_error", http.StatusForbidden: "permission_error",
		http.StatusBadRequest: "invalid_request_error", http.StatusNotFound: "invalid_request_error",
		http.StatusRequestEntityTooLarge: "invalid_request_error", http.StatusUnprocessableEntity: "invalid_request_error",
		http.StatusTooManyRequests: "rate_limit_error", http.StatusPaymentRequired: "insufficient_quota",
		http.StatusBadGateway: "gateway_error", 529: "gateway_error",
	} {
		if got := ErrorType(status); got != want {
			t.Errorf("%d: %s", status, got)
		}
	}
	var body struct {
		Error struct{ Message, Type, Code string }
	}
	b := Client{}.EncodeError(429, "slow down")
	if err := json.Unmarshal(b, &body); err != nil || body.Error.Message != "slow down" || body.Error.Type != "rate_limit_error" ||
		body.Error.Code != "promptgate_rate_limit_error" || b[len(b)-1] != '\n' {
		t.Errorf("%s", b)
	}
	long := strings.Repeat("x", 600)
	for in, want := range map[string]string{
		`{"error":{"message":"nested"}}`: "nested", `{"error":"flat"}`: "flat", `{"message":"top"}`: "top",
		`{"detail":"fastapi"}`: "fastapi", "  plain text \n": "plain text", `{"error":{}}`: `{"error":{}}`,
		long: strings.Repeat("x", 500) + "…",
	} {
		if got := (Upstream{}).ErrorMessage([]byte(in)); got != want {
			t.Errorf("%.30s: %q", in, got)
		}
	}
}
