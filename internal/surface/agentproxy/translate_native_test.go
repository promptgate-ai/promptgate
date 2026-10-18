// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

const chatReq = `{"model":"%s","messages":[{"role":"system","content":"Be terse."},{"role":"user","content":"Hi"}]%s}`

func chat(model, extra string) string {
	return strings.Replace(strings.Replace(chatReq, "%s", model, 1), "%s", extra, 1)
}

func TestOpenAIClientToGemini(t *testing.T) {
	g := newXGW(t, map[string]config.Provider{"google": {Preset: "gemini-native"}},
		map[string]config.Model{"flash": {Provider: "google", Model: "gemini-2.5-flash", Params: map[string]any{"safetySettings": []any{}}}})
	up := g.ups["google"]
	up.body = `{"responseId":"r1","modelVersion":"gemini-2.5-flash-001",
		"candidates":[{"content":{"role":"model","parts":[{"text":"Hello!"}]},"finishReason":"STOP"}],
		"usageMetadata":{"promptTokenCount":8,"candidatesTokenCount":3}}`
	res, body := g.post(t, "/v1/chat/completions", chat("flash", ""))
	var out struct {
		Object  string
		Choices []struct {
			Message      struct{ Content string }
			FinishReason string `json:"finish_reason"`
		}
		Usage map[string]any
	}
	_ = json.Unmarshal([]byte(body), &out)
	if res.StatusCode != 200 || out.Object != "chat.completion" || out.Choices[0].Message.Content != "Hello!" ||
		out.Choices[0].FinishReason != "stop" || out.Usage["prompt_tokens"] != 8.0 {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	sent := up.sent(t)
	if up.path != "/v1/models/gemini-2.5-flash:generateContent" || up.header.Get("X-Goog-Api-Key") != "server-google" ||
		up.header.Get("Authorization") != "" || sent["systemInstruction"] == nil || sent["safetySettings"] == nil {
		t.Errorf("upstream got %s %v %s", up.path, up.header, up.got)
	}
	if e := g.lastEvent(); e.Preset != "gemini" || e.Usage().Input != 8 {
		t.Errorf("event %+v", e)
	}
}

func TestOpenAIClientToCohereStream(t *testing.T) {
	g := newXGW(t, map[string]config.Provider{"cohere": {}}, nil)
	up := g.ups["cohere"]
	up.contentType = "text/event-stream"
	up.body = strings.Join([]string{
		"event: message-start\ndata: {\"type\":\"message-start\",\"id\":\"m1\",\"delta\":{\"message\":{\"role\":\"assistant\",\"content\":[],\"tool_calls\":[]}}}",
		"event: content-delta\ndata: {\"type\":\"content-delta\",\"index\":0,\"delta\":{\"message\":{\"content\":{\"text\":\"Hi \"}}}}",
		"event: content-delta\ndata: {\"type\":\"content-delta\",\"index\":0,\"delta\":{\"message\":{\"content\":{\"text\":\"there\"}}}}",
		"event: message-end\ndata: {\"type\":\"message-end\",\"delta\":{\"finish_reason\":\"COMPLETE\",\"usage\":{\"tokens\":{\"input_tokens\":7,\"output_tokens\":2}}}}",
		""}, "\n\n")
	res, body := g.post(t, "/v1/chat/completions", chat("cohere:command-a", `,"stream":true,"stream_options":{"include_usage":true}`))
	evs := sseEvents(body)
	if res.StatusCode != 200 || len(evs) != 6 || !strings.Contains(evs[1], `"content":"Hi "`) ||
		!strings.Contains(evs[3], `"finish_reason":"stop"`) || !strings.Contains(evs[4], `"prompt_tokens":7`) || evs[5] != "[DONE]" {
		t.Fatalf("%d\n%s", res.StatusCode, strings.Join(evs, "\n"))
	}
	if up.path != "/v1/chat" || up.sent(t)["model"] != "command-a" {
		t.Errorf("upstream got %s %s", up.path, up.got)
	}
}

func TestTranslatedErrors(t *testing.T) {
	g := newXGW(t, map[string]config.Provider{"openai": {}}, nil)
	up := g.ups["openai"]
	up.status, up.body = 429, `{"error":{"message":"Rate limit reached","type":"requests"}}`
	res, body := g.post(t, "/v1/messages", anthropicReq)
	if res.StatusCode != 429 || !strings.Contains(body, `"type":"rate_limit_error"`) ||
		!strings.Contains(body, "provider openai: Rate limit reached") {
		t.Errorf("error: %d %s", res.StatusCode, body)
	}
	up.status, up.body = 0, `not json`
	res, body = g.post(t, "/v1/messages", anthropicReq)
	if res.StatusCode != 502 || !strings.Contains(body, "unreadable answer") || g.lastEvent().Status != 502 {
		t.Errorf("unreadable: %d %s %+v", res.StatusCode, body, g.lastEvent())
	}
	doc := `{"model":"openai:gpt-4o","max_tokens":5,"messages":[{"role":"user","content":[{"type":"document","source":{}}]}]}`
	res, body = g.post(t, "/v1/messages", doc)
	if res.StatusCode != 400 || !strings.Contains(body, "document content cannot be translated") {
		t.Errorf("document: %d %s", res.StatusCode, body)
	}
}

func TestStreamAnsweredWithJSON(t *testing.T) {
	// A provider that ignores stream:true still reaches the client as a stream.
	g := newXGW(t, map[string]config.Provider{"openai": {}}, nil)
	g.ups["openai"].body = `{"id":"c","model":"gpt-4o","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Hi"}}]}`
	res, body := g.post(t, "/v1/messages", strings.Replace(anthropicReq, `"max_tokens"`, `"stream":true,"max_tokens"`, 1))
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || !strings.Contains(body, `"text":"Hi"`) ||
		!strings.Contains(body, "message_stop") {
		t.Errorf("%d %s", res.StatusCode, body)
	}
}

func TestUnservableRoutes(t *testing.T) {
	g := newXGW(t, map[string]config.Provider{"cohere": {}}, nil)
	res, body := g.post(t, "/v1/embeddings", `{"model":"cohere:embed","input":"x"}`)
	if res.StatusCode != 400 || !strings.Contains(body, "provider cohere (cohere) cannot serve /v1/embeddings") {
		t.Errorf("%d %s", res.StatusCode, body)
	}
}
