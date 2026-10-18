// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"errors"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

func decode(t *testing.T, body string) *llm.Request {
	t.Helper()
	req, err := Client{}.DecodeRequest([]byte(body))
	if err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return req
}

func TestDecodeMessages(t *testing.T) {
	req := decode(t, `{"model":"m","messages":[
		{"role":"system","content":"A"},
		{"role":"developer","content":[{"type":"text","text":"B"}]},
		{"role":"user","content":[{"type":"text","text":"look"},
			{"type":"image_url","image_url":{"url":"data:image/png;base64,QUJD"}},
			{"type":"image_url","image_url":{"url":"https://x/y.png"}}]},
		{"role":"assistant","content":null,"tool_calls":[
			{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}},
			{"id":"c2","type":"function","function":{"name":"g","arguments":"oops"}}]},
		{"role":"tool","tool_call_id":"c1","content":"one"},
		{"role":"tool","tool_call_id":"c2","content":[{"type":"text","text":"two"}]},
		{"role":"user","content":"thanks"}]}`)
	if req.System != "A\n\nB" || len(req.Messages) != 3 {
		t.Fatalf("system %q, %d messages", req.System, len(req.Messages))
	}
	u := req.Messages[0].Parts
	if len(u) != 3 || u[1].MediaType != "image/png" || u[1].Data != "QUJD" || u[2].URL != "https://x/y.png" {
		t.Errorf("user parts %+v", u)
	}
	a := req.Messages[1]
	if a.Role != llm.RoleAssistant || len(a.Parts) != 2 || string(a.Parts[0].Args) != `{"a":1}` || string(a.Parts[1].Args) != "{}" {
		t.Errorf("assistant %+v", a)
	}
	// Both tool results and the following user text form one user turn.
	r := req.Messages[2].Parts
	if len(r) != 3 || r[0].Type != llm.PartToolResult || r[0].ID != "c1" || llm.JoinText(r[1].Content) != "two" || r[2].Text != "thanks" {
		t.Errorf("results %+v", r)
	}
}

func TestDecodeParams(t *testing.T) {
	req := decode(t, `{"model":"m","messages":[],"max_tokens":10,"max_completion_tokens":20,
		"temperature":0.5,"top_p":0.9,"seed":7,"presence_penalty":0.1,"frequency_penalty":0.2,
		"stop":"END","stream":true,"stream_options":{"include_usage":true},
		"tools":[{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object"}}}],
		"tool_choice":"required","parallel_tool_calls":false,
		"response_format":{"type":"json_schema","json_schema":{"name":"s","schema":{"type":"object"}}}}`)
	if req.MaxTokens != 20 || *req.Temperature != 0.5 || *req.TopP != 0.9 || *req.Seed != 7 ||
		*req.PresencePenalty != 0.1 || *req.FrequencyPenalty != 0.2 || len(req.Stop) != 1 || req.Stop[0] != "END" ||
		!req.Stream || !req.StreamUsage {
		t.Errorf("params %+v", req)
	}
	if len(req.Tools) != 1 || req.Tools[0].Description != "d" || req.ToolChoice.Mode != llm.ToolAny || !req.ToolChoice.NoParallel {
		t.Errorf("tools %+v %+v", req.Tools, req.ToolChoice)
	}
	if !req.Format.JSON || req.Format.Name != "s" || string(req.Format.Schema) != `{"type":"object"}` {
		t.Errorf("format %+v", req.Format)
	}
	req = decode(t, `{"messages":[],"max_tokens":10,"stop":["a","b"],"response_format":{"type":"json_object"},"tool_choice":null}`)
	if req.MaxTokens != 10 || len(req.Stop) != 2 || !req.Format.JSON || req.Format.Schema != nil || req.ToolChoice.Mode != llm.ToolAuto {
		t.Errorf("second %+v", req)
	}
	if req := decode(t, `{"messages":[],"response_format":{"type":"text"},"stop":null}`); req.Format.JSON || req.Stop != nil {
		t.Errorf("text format %+v", req)
	}
}

func TestDecodeToolChoice(t *testing.T) {
	for in, want := range map[string]llm.ToolChoice{
		`"auto"`: {Mode: llm.ToolAuto}, `"none"`: {Mode: llm.ToolNone}, `"required"`: {Mode: llm.ToolAny},
		`{"type":"function","function":{"name":"f"}}`: {Mode: llm.ToolNamed, Name: "f"},
	} {
		if got := decode(t, `{"messages":[],"tool_choice":`+in+`}`).ToolChoice; got != want {
			t.Errorf("%s: %+v", in, got)
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	for body, want := range map[string]string{
		`{`:                     "unexpected end",
		`{"n":2,"messages":[]}`: "n > 1",
		`{"messages":[{"role":"bot","content":"x"}]}`:                       "role \"bot\"",
		`{"messages":[],"stop":5}`:                                          "stop must be",
		`{"messages":[],"tool_choice":"maybe"}`:                             "not auto, none or required",
		`{"messages":[],"tool_choice":{"type":"function"}}`:                 "must name a function",
		`{"messages":[],"tool_choice":7}`:                                   "must name a function",
		`{"messages":[],"tools":[{"type":"web_search"}]}`:                   "web_search tools",
		`{"messages":[{"role":"user","content":[{"type":"input_audio"}]}]}`: "input_audio content",
		`{"messages":[{"role":"user","content":5}]}`:                        "string or a list",
	} {
		_, err := Client{}.DecodeRequest([]byte(body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
	_, err := Client{}.DecodeRequest([]byte(`{"messages":[{"role":"user","content":[{"type":"file"}]}]}`))
	if !errors.Is(err, llm.ErrUnsupported) {
		t.Errorf("unsupported must wrap ErrUnsupported: %v", err)
	}
	if req := decode(t, `{"n":1,"messages":[]}`); req == nil {
		t.Error("n=1 is fine")
	}
}
