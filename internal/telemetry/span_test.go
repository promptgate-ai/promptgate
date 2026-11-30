// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package telemetry

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/otlp"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

func attrs(s otlp.Span) map[string]string {
	m := map[string]string{}
	for _, a := range s.Attrs {
		m[a.Key] = fmt.Sprint(a.Value())
	}
	return m
}

func TestSpanPerSurface(t *testing.T) {
	tr := &Sink{cost: func(event.Event) (float64, bool) { return 0.25, true }}
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		e      event.Event
		name   string
		status otlp.StatusCode
		want   map[string]string
		events int
	}{
		{event.Event{Time: at, Duration: time.Second, Route: "/v1/messages", Provider: "anthropic", Model: "claude-x", Status: 200,
			Key: "ci", User: "u_1", Stream: true, Fallback: "openai 529"},
			"chat claude-x", otlp.StatusUnset, map[string]string{"gen_ai.operation.name": "chat", "gen_ai.provider.name": "anthropic",
				"promptgate.cost_usd": "0.25", "promptgate.key": "ci", "user.id": "u_1", "promptgate.stream": "true",
				"promptgate.fallback": "openai 529"}, 0},
		{event.Event{Time: at, Route: "/v1/embeddings", Model: "e", Status: 422, Guard: "secrets: blocked aws_access_key", Err: errors.New("blocked")},
			"embeddings e", otlp.StatusUnset, map[string]string{"error.type": "422", "promptgate.guardrails": "secrets: blocked aws_access_key"}, 1},
		{event.Event{Time: at, Route: "/v1/chat/completions", Model: "m", Status: 503, Err: errors.New("provider down")},
			"chat m", otlp.StatusError, map[string]string{"error.type": "503"}, 0},
		{event.Event{Time: at, Surface: event.SurfaceMCP, Route: "tools/call", Provider: "github", Model: "search", Status: 200},
			"tools/call search", otlp.StatusUnset, map[string]string{"mcp.method.name": "tools/call", "gen_ai.tool.name": "search",
				"promptgate.mcp.server": "github"}, 0},
		{event.Event{Time: at, Surface: event.SurfaceAPI, Route: "/v1/charges", Provider: "stripe", Model: "POST", Status: 201},
			"POST stripe", otlp.StatusUnset, map[string]string{"http.request.method": "POST", "promptgate.api": "stripe",
				"url.path": "/v1/charges", "http.response.status_code": "201"}, 0},
	} {
		s := tr.span(c.e)
		got := attrs(s)
		if s.Name != c.name || s.Status != c.status || len(s.Events) != c.events || s.Kind != otlp.KindServer ||
			!s.End.Equal(c.e.Time.Add(c.e.Duration)) || s.Trace.IsZero() || s.ID.IsZero() {
			t.Errorf("%s: %+v", c.name, s)
		}
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, want %q", c.name, k, got[k], v)
			}
		}
		if c.e.Surface != event.SurfaceAI && strings.Contains(fmt.Sprint(got), "gen_ai.usage") {
			t.Errorf("%s: usage on a non-model span", c.name)
		}
	}
}

// TestSampling: sample 0 traces nothing, and Observe never blocks.
func TestSampling(t *testing.T) {
	zero := 0.0
	tr := New(config.Telemetry{ServiceName: "pg", OTLP: config.OTLP{Endpoint: "http://127.0.0.1:9", Protocol: "http/protobuf",
		Traces: config.OTLPTraces{Sample: &zero}}}, Options{})
	for range 100 {
		tr.Observe(event.Event{Route: "/v1/messages"})
	}
	tr.Close(10 * time.Millisecond)
	if st := tr.Stats()["spans"]; st.Sent+st.Failed+st.Dropped != 0 {
		t.Errorf("sample 0 exported something: %+v", st)
	}
}

// TestSpansFollowTheTrace: the request's span takes the ids of its trace
// context, and every provider call is a client span below it.
func TestSpansFollowTheTrace(t *testing.T) {
	tr := &Sink{cost: func(event.Event) (float64, bool) { return 0, false }}
	tc := &tracectx.Context{Trace: [16]byte{9}, Span: [8]byte{1}, Parent: [8]byte{7}, Sampled: true, State: "a=b"}
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	e := event.Event{Time: at, Duration: 3 * time.Second, Route: "/v1/chat/completions", Model: "smart", Status: 200, Trace: tc,
		Extra: &event.Extra{Attempts: []event.Attempt{
			{Span: [8]byte{2}, Provider: "anthropic", Model: "claude", Start: at, Duration: time.Second, Status: 529, Failure: "529"},
			{Span: [8]byte{3}, Provider: "openai", Model: "gpt-4o", Start: at.Add(time.Second), Duration: 2 * time.Second, Status: 200}}}}
	s := tr.span(e)
	if s.Trace != otlp.TraceID(tc.Trace) || s.ID != otlp.SpanID(tc.Span) || s.Parent != otlp.SpanID(tc.Parent) || s.TraceState != "a=b" {
		t.Fatalf("server span %+v", s)
	}
	failed, served := attemptSpan(s, e.Extra.Attempts[0]), attemptSpan(s, e.Extra.Attempts[1])
	if failed.Parent != s.ID || failed.Trace != s.Trace || failed.Kind != otlp.KindClient || failed.Status != otlp.StatusError ||
		failed.Name != "chat claude" || attrs(failed)["error.type"] != "529" || !failed.End.Equal(at.Add(time.Second)) {
		t.Errorf("failed attempt %+v", failed)
	}
	if served.Status != otlp.StatusUnset || attrs(served)["gen_ai.provider.name"] != "openai" || served.ID != otlp.SpanID([8]byte{3}) {
		t.Errorf("served attempt %+v", served)
	}

	// Not sampled at the start: nothing is queued.
	q := &Sink{items: make(chan item, 1), traces: true, sample: 1}
	q.Observe(event.Event{Trace: &tracectx.Context{Sampled: false}})
	if len(q.items) != 0 {
		t.Error("an unsampled trace was queued")
	}
}
