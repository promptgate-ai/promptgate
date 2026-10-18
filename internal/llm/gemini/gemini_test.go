// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

func ptr[T any](v T) *T { return &v }

// sameJSON compares two JSON documents structurally.
func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got invalid JSON %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want invalid JSON: %v", err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestRegistered(t *testing.T) {
	if u, ok := llm.UpstreamFormat("gemini"); !ok || u != (Upstream{}) {
		t.Error("gemini is not registered")
	}
}

func TestEncodePaths(t *testing.T) {
	c, err := Upstream{}.EncodeRequest(&llm.Request{}, "models/gemini-2.5-flash")
	if err != nil || c.Path != "/models/gemini-2.5-flash:generateContent" || c.Query != "" {
		t.Errorf("%+v %v", c, err)
	}
	c, _ = Upstream{}.EncodeRequest(&llm.Request{Stream: true}, "tuned/x y")
	if c.Path != "/models/tuned%2Fx%20y:streamGenerateContent" || c.Query != "alt=sse" {
		t.Errorf("stream: %+v", c)
	}
	sameJSON(t, c.Body, `{"contents":[]}`)
}

func TestEncodeConversation(t *testing.T) {
	req := &llm.Request{
		System: "Be brief.",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Parts: []llm.Part{
				{Type: llm.PartText, Text: "What's in this image?"},
				{Type: llm.PartImage, MediaType: "image/png", Data: "iVBOR"},
				{Type: llm.PartImage, URL: "https://x.test/a.jpg", MediaType: "image/jpeg"},
			}},
			{Role: llm.RoleUser, Parts: []llm.Part{{Type: llm.PartText, Text: "And weather?"}}},
			{Role: llm.RoleAssistant, Parts: []llm.Part{
				{Type: llm.PartText, Text: ""},
				{Type: llm.PartToolCall, ID: "c1", Name: "weather", Args: json.RawMessage(`{"city":"Berlin"}`)},
				{Type: llm.PartToolCall, ID: "c2", Name: "time", Args: json.RawMessage(``)},
			}},
			{Role: llm.RoleUser, Parts: []llm.Part{
				{Type: llm.PartToolResult, ID: "c1", Content: []llm.Part{
					{Type: llm.PartText, Text: "sunny"},
					{Type: llm.PartImage, MediaType: "image/png", Data: "MAP"},
				}},
				{Type: llm.PartToolResult, ID: "c2", IsError: true, Content: []llm.Part{{Type: llm.PartText, Text: "no clock"}}},
			}},
			{Role: llm.RoleAssistant}, // empty: dropped
		},
	}
	c, err := Upstream{}.EncodeRequest(req, "gemini-2.5-pro")
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, c.Body, `{
		"systemInstruction":{"parts":[{"text":"Be brief."}]},
		"contents":[
			{"role":"user","parts":[
				{"text":"What's in this image?"},
				{"inlineData":{"mimeType":"image/png","data":"iVBOR"}},
				{"fileData":{"mimeType":"image/jpeg","fileUri":"https://x.test/a.jpg"}},
				{"text":"And weather?"}]},
			{"role":"model","parts":[
				{"functionCall":{"name":"weather","args":{"city":"Berlin"}}},
				{"functionCall":{"name":"time","args":{}}}]},
			{"role":"user","parts":[
				{"functionResponse":{"name":"weather","response":{"content":"sunny"}}},
				{"inlineData":{"mimeType":"image/png","data":"MAP"}},
				{"functionResponse":{"name":"time","response":{"error":"no clock"}}}]}
		]}`)
}

func TestUnknownToolResult(t *testing.T) {
	req := &llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Type: llm.PartToolResult, ID: "zz"}}}}}
	if _, err := (Upstream{}).EncodeRequest(req, "m"); !errors.Is(err, llm.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
}

func TestEncodeTools(t *testing.T) {
	tools := []llm.Tool{
		{Name: "weather", Description: "Get weather", Schema: json.RawMessage(`{"type":"object","additionalProperties":false}`)},
		{Name: "ping"},
	}
	for mode, want := range map[llm.ToolChoice]string{
		{Mode: llm.ToolAuto}:                ``,
		{Mode: llm.ToolNone}:                `,"toolConfig":{"functionCallingConfig":{"mode":"NONE"}}`,
		{Mode: llm.ToolAny}:                 `,"toolConfig":{"functionCallingConfig":{"mode":"ANY"}}`,
		{Mode: llm.ToolNamed, Name: "ping"}: `,"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["ping"]}}`,
	} {
		c, err := Upstream{}.EncodeRequest(&llm.Request{Tools: tools, ToolChoice: mode}, "m")
		if err != nil {
			t.Fatal(err)
		}
		sameJSON(t, c.Body, `{"contents":[],"tools":[{"functionDeclarations":[
			{"name":"weather","description":"Get weather","parametersJsonSchema":{"type":"object","additionalProperties":false}},
			{"name":"ping"}]}]`+want+`}`)
	}
}

func TestEncodeGenerationConfig(t *testing.T) {
	req := &llm.Request{MaxTokens: 100, Temperature: ptr(0.0), TopP: ptr(0.9), TopK: ptr(40),
		Stop: []string{"END"}, PresencePenalty: ptr(0.5), FrequencyPenalty: ptr(-0.5), Seed: ptr(int64(7)),
		Format: llm.Format{JSON: true, Schema: json.RawMessage(`{"type":"object"}`)}}
	c, _ := Upstream{}.EncodeRequest(req, "m")
	sameJSON(t, c.Body, `{"contents":[],"generationConfig":{
		"maxOutputTokens":100,"temperature":0,"topP":0.9,"topK":40,"stopSequences":["END"],
		"presencePenalty":0.5,"frequencyPenalty":-0.5,"seed":7,
		"responseMimeType":"application/json","responseJsonSchema":{"type":"object"}}}`)
	c, _ = Upstream{}.EncodeRequest(&llm.Request{Format: llm.Format{JSON: true}}, "m")
	sameJSON(t, c.Body, `{"contents":[],"generationConfig":{"responseMimeType":"application/json"}}`)
}
