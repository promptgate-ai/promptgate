// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// read feeds an SSE body through the parser and reader in small chunks.
func read(t *testing.T, body string) ([]llm.Delta, error) {
	t.Helper()
	var p sse.Parser
	r := Upstream{}.NewStreamReader()
	var out []llm.Delta
	emit := func(d llm.Delta) { out = append(out, d) }
	feed := func(ev sse.Event) error { return r.Read(ev, emit) }
	for i := 0; i < len(body); i += 7 {
		if err := p.Feed([]byte(body[i:min(i+7, len(body))]), feed); err != nil {
			return out, err
		}
	}
	return out, p.Flush(feed)
}

const textStream = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"pondering","thought":true}]}}],"modelVersion":"gemini-2.5-flash","responseId":"r1"}

data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Hello"}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1},"modelVersion":"gemini-2.5-flash","responseId":"r1"}

data: {"candidates":[{"content":{"role":"model","parts":[{"text":" world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3,"thoughtsTokenCount":4},"modelVersion":"gemini-2.5-flash","responseId":"r1"}

`

func TestStreamText(t *testing.T) {
	got, err := read(t, textStream)
	if err != nil {
		t.Fatal(err)
	}
	want := []llm.Delta{
		{Kind: llm.DeltaStart, ID: "r1", Model: "gemini-2.5-flash"},
		{Kind: llm.DeltaText, Text: "Hello"},
		{Kind: llm.DeltaUsage, Usage: usage.Usage{Input: 10, Output: 1, Model: "gemini-2.5-flash"}},
		{Kind: llm.DeltaText, Text: " world"},
		{Kind: llm.DeltaStop, Stop: llm.StopEnd},
		{Kind: llm.DeltaUsage, Usage: usage.Usage{Input: 10, Output: 7, Model: "gemini-2.5-flash"}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d deltas: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("delta %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestStreamToolCalls(t *testing.T) {
	body := "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Checking.\"},{\"functionCall\":{\"name\":\"weather\",\"args\":{\"city\":\"Berlin\"}}}]}}]}\r\n\r\n" +
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"id\":\"x9\",\"name\":\"time\",\"args\":{}}}]},\"finishReason\":\"STOP\"}]}\n\n" +
		"data: \n\n"
	got, err := read(t, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 7 || got[0].Kind != llm.DeltaStart || !strings.HasPrefix(got[0].ID, "gemini-") {
		t.Fatalf("%+v", got)
	}
	if d := got[2]; d.Kind != llm.DeltaToolStart || d.Index != 0 || d.Name != "weather" || !strings.HasPrefix(d.ID, "call_") {
		t.Errorf("first call: %+v", d)
	}
	if d := got[3]; d.Kind != llm.DeltaToolArgs || d.Index != 0 || d.Text != `{"city":"Berlin"}` {
		t.Errorf("first args: %+v", d)
	}
	if d := got[4]; d.Kind != llm.DeltaToolStart || d.Index != 1 || d.ID != "x9" {
		t.Errorf("second call: %+v", d)
	}
	if d := got[6]; d.Kind != llm.DeltaStop || d.Stop != llm.StopToolUse {
		t.Errorf("stop: %+v", d)
	}
}

func TestStreamBlockedAndBadJSON(t *testing.T) {
	got, err := read(t, "data: {\"promptFeedback\":{\"blockReason\":\"SAFETY\"}}\n\n")
	if err != nil || len(got) != 2 || got[1].Kind != llm.DeltaStop || got[1].Stop != llm.StopRefusal {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := read(t, "data: {nope\n\n"); err == nil {
		t.Error("bad JSON must fail")
	}
}
