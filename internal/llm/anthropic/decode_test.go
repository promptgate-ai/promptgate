// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anthropic

import (
	"errors"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

func decode(t *testing.T, body string) *llm.Request {
	t.Helper()
	r, err := Client{}.DecodeRequest([]byte(body))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func TestDecodeBasics(t *testing.T) {
	r := decode(t, `{"model":"m","max_tokens":10,"temperature":0.5,"top_p":0.9,"top_k":40,
		"stop_sequences":["X"],"stream":true,"metadata":{"user_id":"u"},"thinking":{"type":"enabled"},
		"system":"Be terse.","messages":[{"role":"user","content":"Hi"},{"role":"assistant","content":"Hello"}]}`)
	if r.Model != "m" || r.MaxTokens != 10 || *r.Temperature != 0.5 || *r.TopP != 0.9 || *r.TopK != 40 ||
		r.Stop[0] != "X" || !r.Stream || r.System != "Be terse." || len(r.Messages) != 2 ||
		r.Messages[0].Role != llm.RoleUser || r.Messages[1].Role != llm.RoleAssistant ||
		r.Messages[1].Parts[0].Text != "Hello" {
		t.Errorf("request = %+v", r)
	}
	r = decode(t, `{"system":[{"type":"text","text":"A","cache_control":{"type":"ephemeral"}},{"type":"text","text":"B"}],"messages":[]}`)
	if r.System != "AB" || r.Temperature != nil || r.TopK != nil {
		t.Errorf("system blocks = %q", r.System)
	}
}

func TestDecodeBlocks(t *testing.T) {
	r := decode(t, `{"messages":[
		{"role":"user","content":[{"type":"text","text":"look"},
			{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QUJD"}},
			{"type":"image","source":{"type":"url","url":"https://x/y.png"}}]},
		{"role":"assistant","content":[{"type":"thinking","thinking":"hmm","signature":"s"},
			{"type":"redacted_thinking","data":"x"},{"type":"tool_use","id":"t1","name":"f","input":{"a":1}}]},
		{"role":"user","content":[
			{"type":"tool_result","tool_use_id":"t1","content":"ok"},
			{"type":"tool_result","tool_use_id":"t2","is_error":true,
				"content":[{"type":"text","text":"bad"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"Zg=="}}]}]}]}`)
	u := r.Messages[0].Parts
	if len(u) != 3 || u[1].Type != llm.PartImage || u[1].MediaType != "image/png" || u[1].Data != "QUJD" || u[2].URL != "https://x/y.png" {
		t.Errorf("user parts = %+v", u)
	}
	a := r.Messages[1].Parts
	if len(a) != 1 || a[0].Type != llm.PartToolCall || a[0].ID != "t1" || a[0].Name != "f" || string(a[0].Args) != `{"a":1}` {
		t.Errorf("assistant parts = %+v", a)
	}
	tr := r.Messages[2].Parts
	if len(tr) != 2 || tr[0].Type != llm.PartToolResult || tr[0].ID != "t1" || tr[0].Content[0].Text != "ok" || tr[0].IsError ||
		!tr[1].IsError || len(tr[1].Content) != 2 || tr[1].Content[1].Type != llm.PartImage {
		t.Errorf("tool results = %+v", tr)
	}
}

func TestDecodeTools(t *testing.T) {
	r := decode(t, `{"messages":[],"tools":[{"name":"f","description":"d","input_schema":{"type":"object"}},
		{"type":"custom","name":"g","input_schema":{}}],"tool_choice":{"type":"tool","name":"f","disable_parallel_tool_use":true}}`)
	if len(r.Tools) != 2 || r.Tools[0].Name != "f" || r.Tools[0].Description != "d" || string(r.Tools[0].Schema) != `{"type":"object"}` ||
		r.ToolChoice.Mode != llm.ToolNamed || r.ToolChoice.Name != "f" || !r.ToolChoice.NoParallel {
		t.Errorf("tools = %+v %+v", r.Tools, r.ToolChoice)
	}
	for typ, want := range map[string]llm.ToolMode{"auto": llm.ToolAuto, "any": llm.ToolAny, "none": llm.ToolNone} {
		r := decode(t, `{"messages":[],"tool_choice":{"type":"`+typ+`"}}`)
		if r.ToolChoice.Mode != want || r.ToolChoice.NoParallel {
			t.Errorf("%s: %+v", typ, r.ToolChoice)
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	cases := map[string]string{
		`{"messages":[{"role":"user","content":[{"type":"document","source":{}}]}]}`:                        "document content cannot be translated",
		`{"messages":[{"role":"user","content":[{"type":"search_result"}]}]}`:                               "search result content cannot be translated",
		`{"messages":[],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`:                      "server tool web_search cannot be translated",
		`{"messages":[{"role":"user","content":[{"type":"image"}]}]}`:                                       "image without source",
		`{"messages":[{"role":"system","content":"x"}]}`:                                                    `role "system" is not supported`,
		`{"messages":[{"role":"user","content":42}]}`:                                                       "content must be a string or a list of blocks",
		`{"system":42,"messages":[]}`:                                                                       "system: content must be",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"document"}]}]}]}`: "tool_result: document content",
		`{"messages":`: "unexpected end of JSON input",
	}
	for body, want := range cases {
		_, err := Client{}.DecodeRequest([]byte(body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", body, err, want)
		}
	}
	_, err := Client{}.DecodeRequest([]byte(`{"messages":[{"role":"user","content":[{"type":"document"}]}]}`))
	if !errors.Is(err, llm.ErrUnsupported) {
		t.Errorf("document error must wrap ErrUnsupported: %v", err)
	}
}
