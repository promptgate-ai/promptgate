// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"encoding/json"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

func encode(t *testing.T, u Upstream, req *llm.Request) map[string]any {
	t.Helper()
	call, err := u.EncodeRequest(req, "gpt-x")
	if err != nil || call.Path != "/chat/completions" || call.Query != "" {
		t.Fatalf("encode: %+v %v", call, err)
	}
	var m map[string]any
	if err := json.Unmarshal(call.Body, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func ptr[T any](v T) *T { return &v }

func TestEncodeMessages(t *testing.T) {
	img := llm.Part{Type: llm.PartImage, MediaType: "image/png", Data: "QUJD"}
	req := &llm.Request{System: "S", Messages: []llm.Message{
		{Role: llm.RoleUser, Parts: []llm.Part{{Type: llm.PartText, Text: "hi"}}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Type: llm.PartToolCall, ID: "c1", Name: "f", Args: json.RawMessage(`{"a":1}`)}}},
		{Role: llm.RoleUser, Parts: []llm.Part{
			{Type: llm.PartToolResult, ID: "c1", Content: []llm.Part{{Type: llm.PartText, Text: "ok"}, img}},
			{Type: llm.PartToolResult, ID: "c2", IsError: true, Content: []llm.Part{{Type: llm.PartText, Text: "boom"}}},
			{Type: llm.PartText, Text: "next"}, {Type: llm.PartImage, URL: "https://x/i.png"},
		}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Type: llm.PartText, Text: "done"}}},
	}}
	msgs := encode(t, Upstream{}, req)["messages"].([]any)
	m := func(i int) map[string]any { return msgs[i].(map[string]any) }
	if len(msgs) != 8 {
		t.Fatalf("messages: %v", msgs)
	}
	if m(0)["role"] != "system" || m(0)["content"] != "S" || m(1)["content"] != "hi" {
		t.Errorf("head: %v %v", m(0), m(1))
	}
	if _, has := m(2)["content"]; has || m(2)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)["arguments"] != `{"a":1}` {
		t.Errorf("assistant without text must omit content: %v", m(2))
	}
	if m(3)["role"] != "tool" || m(3)["tool_call_id"] != "c1" || m(3)["content"] != "ok" ||
		m(4)["tool_call_id"] != "c2" || m(4)["content"] != "Error: boom" {
		t.Errorf("tool messages: %v %v", m(3), m(4))
	}
	// Images from tool results follow as a user message, then the user's own content.
	imgs := m(5)["content"].([]any)
	if m(5)["role"] != "user" || len(imgs) != 1 || imgs[0].(map[string]any)["image_url"].(map[string]any)["url"] != "data:image/png;base64,QUJD" {
		t.Errorf("tool images: %v", m(5))
	}
	rest := m(6)["content"].([]any)
	if len(rest) != 2 || rest[0].(map[string]any)["text"] != "next" || rest[1].(map[string]any)["image_url"].(map[string]any)["url"] != "https://x/i.png" {
		t.Errorf("user rest: %v", m(6))
	}
	if m(7)["content"] != "done" {
		t.Errorf("last: %v", m(7))
	}
}

func TestEncodeParams(t *testing.T) {
	req := &llm.Request{MaxTokens: 50, Temperature: ptr(0.3), TopP: ptr(0.8), TopK: ptr(5), Seed: ptr(int64(9)),
		PresencePenalty: ptr(0.1), FrequencyPenalty: ptr(0.2), Stop: []string{"x", "y"}, Stream: true,
		Tools:      []llm.Tool{{Name: "f", Description: "d"}, {Name: "g", Schema: json.RawMessage(`{"type":"object","required":["a"]}`)}},
		ToolChoice: llm.ToolChoice{Mode: llm.ToolNamed, Name: "g", NoParallel: true},
		Format:     llm.Format{JSON: true, Schema: json.RawMessage(`{"type":"object"}`)}}
	m := encode(t, Upstream{MaxCompletionTokens: true}, req)
	if m["model"] != "gpt-x" || m["max_completion_tokens"] != 50.0 || m["max_tokens"] != nil || m["temperature"] != 0.3 ||
		m["top_p"] != 0.8 || m["top_k"] != nil || m["seed"] != 9.0 || m["presence_penalty"] != 0.1 || m["frequency_penalty"] != 0.2 ||
		len(m["stop"].([]any)) != 2 || m["stream"] != true || m["stream_options"].(map[string]any)["include_usage"] != true {
		t.Errorf("params %v", m)
	}
	tools := m["tools"].([]any)
	f0 := tools[0].(map[string]any)["function"].(map[string]any)
	if f0["parameters"].(map[string]any)["type"] != "object" || f0["description"] != "d" {
		t.Errorf("empty schema placeholder: %v", f0)
	}
	if tc := m["tool_choice"].(map[string]any); tc["type"] != "function" || tc["function"].(map[string]any)["name"] != "g" || m["parallel_tool_calls"] != false {
		t.Errorf("tool choice: %v %v", m["tool_choice"], m["parallel_tool_calls"])
	}
	rf := m["response_format"].(map[string]any)
	if rf["type"] != "json_schema" || rf["json_schema"].(map[string]any)["name"] != "response" {
		t.Errorf("format: %v", rf)
	}

	m = encode(t, Upstream{}, &llm.Request{MaxTokens: 7, Format: llm.Format{JSON: true, Name: "n"}})
	if m["max_tokens"] != 7.0 || m["max_completion_tokens"] != nil || m["stream"] != nil || m["stream_options"] != nil ||
		m["response_format"].(map[string]any)["type"] != "json_object" || m["stop"] != nil {
		t.Errorf("compatible: %v", m)
	}
	// Tool settings are only sent with tools.
	m = encode(t, Upstream{}, &llm.Request{ToolChoice: llm.ToolChoice{Mode: llm.ToolAny, NoParallel: true}})
	if m["tool_choice"] != nil || m["parallel_tool_calls"] != nil || m["tools"] != nil {
		t.Errorf("no tools: %v", m)
	}
	m = encode(t, Upstream{}, &llm.Request{Format: llm.Format{JSON: true, Name: "mine", Schema: json.RawMessage(`{}`)}})
	if m["response_format"].(map[string]any)["json_schema"].(map[string]any)["name"] != "mine" {
		t.Errorf("schema name: %v", m)
	}
}

func TestEncodeToolChoiceModes(t *testing.T) {
	tools := []llm.Tool{{Name: "f"}}
	for mode, want := range map[llm.ToolMode]any{llm.ToolAuto: nil, llm.ToolNone: "none", llm.ToolAny: "required"} {
		m := encode(t, Upstream{}, &llm.Request{Tools: tools, ToolChoice: llm.ToolChoice{Mode: mode}})
		if m["tool_choice"] != want {
			t.Errorf("mode %d: %v", mode, m["tool_choice"])
		}
	}
}
