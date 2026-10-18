// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cohere

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

func f64(v float64) *float64 { return &v }

// sameJSON compares two documents structurally.
func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got invalid JSON: %s", got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want invalid JSON: %v", err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func encode(t *testing.T, req *llm.Request) llm.Call {
	t.Helper()
	call, err := Upstream{}.EncodeRequest(req, "command-a-03-2025")
	if err != nil {
		t.Fatal(err)
	}
	return call
}

func TestRegistered(t *testing.T) {
	if u, ok := llm.UpstreamFormat("cohere"); !ok || u != (Upstream{}) {
		t.Error("cohere is not registered")
	}
}

func TestEncodeRequest(t *testing.T) {
	k, seed := 40, int64(7)
	req := &llm.Request{
		System: "Be brief.",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Parts: []llm.Part{{Type: llm.PartText, Text: "Weather in Berlin?"}}},
			{Role: llm.RoleAssistant, Parts: []llm.Part{
				{Type: llm.PartText, Text: "Checking."},
				{Type: llm.PartToolCall, ID: "c1", Name: "weather", Args: json.RawMessage(`{"city":"Berlin"}`)},
				{Type: llm.PartToolCall, ID: "c2", Name: "time", Args: json.RawMessage(``)},
			}},
			{Role: llm.RoleUser, Parts: []llm.Part{
				{Type: llm.PartText, Text: "Thanks"},
				{Type: llm.PartToolResult, ID: "c1", Content: []llm.Part{{Type: llm.PartText, Text: "12°C"}}},
				{Type: llm.PartToolResult, ID: "c2", IsError: true, Content: []llm.Part{{Type: llm.PartText, Text: "no clock"}}},
			}},
		},
		Tools:     []llm.Tool{{Name: "weather", Description: "Weather now", Schema: json.RawMessage(`{"type":"object"}`)}},
		MaxTokens: 300, Temperature: f64(0.2), TopP: f64(0.9), TopK: &k, Seed: &seed,
		FrequencyPenalty: f64(0.1), PresencePenalty: f64(0.3), Stop: []string{"END"}, Stream: true,
		Format: llm.Format{JSON: true, Schema: json.RawMessage(`{"type":"object"}`)},
	}
	call := encode(t, req)
	if call.Path != "/chat" || call.Query != "" {
		t.Errorf("call = %s?%s", call.Path, call.Query)
	}
	sameJSON(t, call.Body, `{
	  "model": "command-a-03-2025", "stream": true, "max_tokens": 300, "temperature": 0.2, "p": 0.9, "k": 40,
	  "seed": 7, "frequency_penalty": 0.1, "presence_penalty": 0.3, "stop_sequences": ["END"],
	  "messages": [
	    {"role": "system", "content": "Be brief."},
	    {"role": "user", "content": "Weather in Berlin?"},
	    {"role": "assistant", "content": "Checking.", "tool_calls": [
	      {"id": "c1", "type": "function", "function": {"name": "weather", "arguments": "{\"city\":\"Berlin\"}"}},
	      {"id": "c2", "type": "function", "function": {"name": "time", "arguments": "{}"}}]},
	    {"role": "tool", "tool_call_id": "c1", "content": [{"type": "text", "text": "12°C"}]},
	    {"role": "tool", "tool_call_id": "c2", "content": [{"type": "text", "text": "no clock"}]},
	    {"role": "user", "content": "Thanks"}
	  ],
	  "tools": [{"type": "function", "function": {"name": "weather", "description": "Weather now", "parameters": {"type": "object"}}}],
	  "response_format": {"type": "json_object", "json_schema": {"type": "object"}}
	}`)
}

func TestEncodeImages(t *testing.T) {
	png := llm.Part{Type: llm.PartImage, MediaType: "image/png", Data: "AAAA"}
	req := &llm.Request{Messages: []llm.Message{
		{Role: llm.RoleUser, Parts: []llm.Part{{Type: llm.PartText, Text: "What is this?"}, {Type: llm.PartImage, URL: "https://x/y.jpg"}}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Type: llm.PartToolCall, ID: "s", Name: "shot", Args: json.RawMessage(`{}`)}}},
		{Role: llm.RoleUser, Parts: []llm.Part{{Type: llm.PartToolResult, ID: "s", Content: []llm.Part{{Type: llm.PartText, Text: "see image"}, png}}}},
	}}
	sameJSON(t, encode(t, req).Body, `{"model": "command-a-03-2025", "messages": [
	  {"role": "user", "content": [{"type": "text", "text": "What is this?"}, {"type": "image_url", "image_url": {"url": "https://x/y.jpg"}}]},
	  {"role": "assistant", "tool_calls": [{"id": "s", "type": "function", "function": {"name": "shot", "arguments": "{}"}}]},
	  {"role": "tool", "tool_call_id": "s", "content": [{"type": "text", "text": "see image"}]},
	  {"role": "user", "content": [{"type": "image_url", "image_url": {"url": "data:image/png;base64,AAAA"}}]}
	]}`)
}

func TestToolChoice(t *testing.T) {
	tools := []llm.Tool{{Name: "a"}, {Name: "b"}}
	for _, tc := range []struct {
		choice llm.ToolChoice
		mode   string
		names  []string
	}{
		{llm.ToolChoice{Mode: llm.ToolAuto}, "", []string{"a", "b"}},
		{llm.ToolChoice{Mode: llm.ToolNone}, "NONE", []string{"a", "b"}},
		{llm.ToolChoice{Mode: llm.ToolAny}, "REQUIRED", []string{"a", "b"}},
		{llm.ToolChoice{Mode: llm.ToolNamed, Name: "b"}, "REQUIRED", []string{"b"}},
	} {
		var body request
		if err := json.Unmarshal(encode(t, &llm.Request{Tools: tools, ToolChoice: tc.choice}).Body, &body); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, x := range body.Tools {
			names = append(names, x.Function.Name)
		}
		if body.ToolChoice != tc.mode || !reflect.DeepEqual(names, tc.names) {
			t.Errorf("%+v: tool_choice=%q tools=%v", tc.choice, body.ToolChoice, names)
		}
	}
	_, err := Upstream{}.EncodeRequest(&llm.Request{Tools: tools, ToolChoice: llm.ToolChoice{Mode: llm.ToolNamed, Name: "zzz"}}, "m")
	if !errors.Is(err, llm.ErrUnsupported) {
		t.Errorf("unknown named tool: %v", err)
	}
}

func TestErrorMessage(t *testing.T) {
	long := make([]byte, 800)
	for i := range long {
		long[i] = 'x'
	}
	for body, want := range map[string]string{
		`{"message":"invalid api token"}`:             "invalid api token",
		`{"error":{"message":"upstream overloaded"}}`: "upstream overloaded",
		"  Bad Gateway \n":                            "Bad Gateway",
		`{"error":"flat"}`:                            `{"error":"flat"}`,
		string(long):                                  string(long[:maxErrorText]),
	} {
		if got := (Upstream{}).ErrorMessage([]byte(body)); got != want {
			t.Errorf("ErrorMessage(%.40q) = %.40q, want %.40q", body, got, want)
		}
	}
}
