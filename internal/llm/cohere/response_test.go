// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cohere

import (
	"reflect"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestDecodeResponse(t *testing.T) {
	body := `{"id":"r1","finish_reason":"TOOL_CALL","message":{"role":"assistant",
	  "tool_plan":"I will check the weather.",
	  "content":[{"type":"text","text":"Let me look."}],
	  "tool_calls":[{"id":"w1","type":"function","function":{"name":"weather","arguments":"{\"city\":\"Berlin\"}"}},
	                {"id":"w2","type":"function","function":{"name":"time","arguments":""}}]},
	  "usage":{"billed_units":{"input_tokens":5,"output_tokens":7},"tokens":{"input_tokens":50,"output_tokens":70}}}`
	r, err := Upstream{}.DecodeResponse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := &llm.Response{ID: "r1", Stop: llm.StopToolUse, Usage: usage.Usage{Input: 50, Output: 70}, Parts: []llm.Part{
		{Type: llm.PartText, Text: "Let me look."},
		{Type: llm.PartToolCall, ID: "w1", Name: "weather", Args: []byte(`{"city":"Berlin"}`)},
		{Type: llm.PartToolCall, ID: "w2", Name: "time", Args: []byte(`{}`)},
	}}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("got %+v\nwant %+v", r, want)
	}
	if _, err := (Upstream{}).DecodeResponse([]byte("nope")); err == nil {
		t.Error("bad JSON must fail")
	}
}

func TestDecodeUsageAndStop(t *testing.T) {
	for body, want := range map[string]llm.Response{
		`{"finish_reason":"COMPLETE","message":{"content":[{"type":"text","text":"hi"}]},"usage":{"billed_units":{"input_tokens":3,"output_tokens":4}}}`: {
			Stop: llm.StopEnd, Usage: usage.Usage{Input: 3, Output: 4}},
		`{"finish_reason":"MAX_TOKENS","message":{},"usage":{"tokens":{"input_tokens":0,"output_tokens":0},"billed_units":{"input_tokens":1,"output_tokens":2}}}`: {
			Stop: llm.StopMaxTokens, Usage: usage.Usage{Input: 1, Output: 2}},
		`{"finish_reason":"STOP_SEQUENCE","message":{}}`:    {Stop: llm.StopSequence},
		`{"finish_reason":"ERROR","message":{},"usage":{}}`: {Stop: llm.StopEnd},
		`{"finish_reason":"COMPLETE","message":{"tool_calls":[{"id":"x","function":{"name":"f","arguments":"{}"}}]}}`: {
			Stop: llm.StopToolUse},
	} {
		r, err := Upstream{}.DecodeResponse([]byte(body))
		if err != nil || r.Stop != want.Stop || r.Usage != want.Usage {
			t.Errorf("%s: stop=%v usage=%+v err=%v", body, r.Stop, r.Usage, err)
		}
	}
}

// fixture is a realistic v2 stream: text, a tool plan, two tool calls.
const fixture = `event: message-start
data: {"id":"s1","type":"message-start","delta":{"message":{"role":"assistant","content":[],"tool_plan":"","tool_calls":[],"citations":[]}}}

event: content-start
data: {"type":"content-start","index":0,"delta":{"message":{"content":{"type":"text","text":""}}}}

event: content-delta
data: {"type":"content-delta","index":0,"delta":{"message":{"content":{"text":"Hel"}}}}

event: content-delta
data: {"type":"content-delta","index":0,"delta":{"message":{"content":{"text":"lo"}}}}

event: content-end
data: {"type":"content-end","index":0}

event: tool-plan-delta
data: {"type":"tool-plan-delta","delta":{"message":{"tool_plan":"I will call tools."}}}

event: tool-call-start
data: {"type":"tool-call-start","index":3,"delta":{"message":{"tool_calls":{"id":"t1","type":"function","function":{"name":"weather","arguments":""}}}}}

event: tool-call-delta
data: {"type":"tool-call-delta","index":3,"delta":{"message":{"tool_calls":{"function":{"arguments":"{\"city\":"}}}}}

event: tool-call-delta
data: {"type":"tool-call-delta","index":3,"delta":{"message":{"tool_calls":{"function":{"arguments":"\"Berlin\"}"}}}}}

event: tool-call-end
data: {"type":"tool-call-end","index":3}

event: tool-call-start
data: {"type":"tool-call-start","index":4,"delta":{"message":{"tool_calls":{"id":"t2","type":"function","function":{"name":"time","arguments":"{}"}}}}}

event: tool-call-end
data: {"type":"tool-call-end","index":4}

event: message-end
data: {"type":"message-end","delta":{"finish_reason":"COMPLETE","usage":{"billed_units":{"input_tokens":9,"output_tokens":11},"tokens":{"input_tokens":90,"output_tokens":110}}}}

`

func TestStreamReader(t *testing.T) {
	r := Upstream{}.NewStreamReader()
	var got []llm.Delta
	emit := func(d llm.Delta) { got = append(got, d) }
	var p sse.Parser
	feed := func(ev sse.Event) error { return r.Read(ev, emit) }
	// Feed in awkward chunks to exercise line reassembly.
	for i := 0; i < len(fixture); i += 37 {
		end := min(i+37, len(fixture))
		if err := p.Feed([]byte(fixture[i:end]), feed); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(feed); err != nil {
		t.Fatal(err)
	}
	want := []llm.Delta{
		{Kind: llm.DeltaStart, ID: "s1"},
		{Kind: llm.DeltaText, Text: "Hel"},
		{Kind: llm.DeltaText, Text: "lo"},
		{Kind: llm.DeltaToolStart, Index: 0, ID: "t1", Name: "weather"},
		{Kind: llm.DeltaToolArgs, Index: 0, Text: `{"city":`},
		{Kind: llm.DeltaToolArgs, Index: 0, Text: `"Berlin"}`},
		{Kind: llm.DeltaToolStart, Index: 1, ID: "t2", Name: "time"},
		{Kind: llm.DeltaToolArgs, Index: 1, Text: `{}`},
		{Kind: llm.DeltaUsage, Usage: usage.Usage{Input: 90, Output: 110}},
		{Kind: llm.DeltaStop, Stop: llm.StopToolUse},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
}

func TestStreamReaderEdges(t *testing.T) {
	r := Upstream{}.NewStreamReader()
	var got []llm.Delta
	emit := func(d llm.Delta) { got = append(got, d) }
	// Arguments before any tool-call-start and empty text are ignored.
	for _, data := range []string{
		`{"type":"tool-call-delta","delta":{"message":{"tool_calls":{"function":{"arguments":"x"}}}}}`,
		`{"type":"content-delta","delta":{"message":{"content":{"text":""}}}}`,
		`{"type":"citation-start","index":0}`,
		`{"type":"message-end","delta":{"finish_reason":"MAX_TOKENS"}}`,
	} {
		if err := r.Read(sse.Event{Data: []byte(data)}, emit); err != nil {
			t.Fatal(err)
		}
	}
	want := []llm.Delta{{Kind: llm.DeltaUsage}, {Kind: llm.DeltaStop, Stop: llm.StopMaxTokens}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	for _, data := range []string{"{broken", `{"type":"content-delta","delta":{"message":{"content":[1]}}}`,
		`{"type":"tool-call-start","delta":{"message":{"tool_calls":"x"}}}`} {
		if err := r.Read(sse.Event{Data: []byte(data)}, emit); err == nil {
			t.Errorf("bad JSON %s: %v", data, err)
		}
	}
}
