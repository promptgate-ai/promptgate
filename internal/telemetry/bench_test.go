// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package telemetry

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/otlp"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

func benchEvent() event.Event {
	tc := tracectx.Start(http.Header{}, 1)
	return event.Event{Time: time.Now(), Duration: 300 * time.Millisecond, Route: "/v1/chat/completions", Provider: "openai",
		Model: "gpt-5", Key: "ci", Status: 200, Trace: tc,
		Extra: &event.Extra{Attempts: []event.Attempt{{Span: tracectx.NewSpanID(), Provider: "openai", Model: "gpt-5",
			Start: time.Now(), Duration: 290 * time.Millisecond, Status: 200}}}}
}

// BenchmarkTraceStart: what a traced request adds at its start —
// reading traceparent (here: none) and making ids.
func BenchmarkTraceStart(b *testing.B) {
	h := http.Header{}
	for b.Loop() {
		_ = tracectx.Start(h, 1)
	}
}

// BenchmarkObserve: what the request goroutine pays at its end — the
// sampling decision and a queue send.
func BenchmarkObserve(b *testing.B) {
	s := &Sink{traces: true, logs: true, sample: 1, items: make(chan item, 1<<20)}
	e := benchEvent()
	for b.Loop() {
		s.Observe(e)
	}
}

// BenchmarkSpan: building the request's span and its attempt's span, on
// the sink's goroutine.
func BenchmarkSpan(b *testing.B) {
	s := &Sink{cost: func(event.Event) (float64, bool) { return 0.01, true }}
	e := benchEvent()
	for b.Loop() {
		sp := s.span(e)
		_ = attemptSpan(sp, e.Extra.Attempts[0])
	}
}

// BenchmarkEncode512: one export request of a full batch.
func BenchmarkEncode512(b *testing.B) {
	s := &Sink{cost: func(event.Event) (float64, bool) { return 0.01, true }}
	spans := make([]otlp.Span, 512)
	for i := range spans {
		spans[i] = s.span(benchEvent())
	}
	b.ResetTimer()
	for b.Loop() {
		_ = otlp.EncodeTraces(otlp.Resource{}, otlp.Scope{Name: "promptgate"}, spans)
	}
}

// BenchmarkSink: everything a request costs once traces and logs are
// on — span, attempt span, log record, encoding, gzip and the export
// to a collector that discards it.
func BenchmarkSink(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer srv.Close()
	s := New(config.Telemetry{OTLP: config.OTLP{Endpoint: srv.URL, Logs: config.OTLPLogs{Enabled: true}}}, Options{})
	e := benchEvent()
	var n int64
	for b.Loop() {
		s.Observe(e)
		// Stay below every queue's drop point: what this costs is the
		// question, not how much a full queue throws away.
		for n++; n-s.exp.LogStats().Sent > 2048 || 2*n-s.exp.Stats().Sent > 4096; {
			time.Sleep(50 * time.Microsecond)
		}
	}
	s.Close(10 * time.Second)
	if st := s.Stats(); st["spans"].Dropped+st["logs"].Dropped > 0 {
		b.Fatalf("dropped: %+v", st)
	}
}

// TestAllocs keeps what a request costs in allocations from creeping
// back: the trace context on the request path, and its span, attempt
// span and log record on the sink's goroutine (21 before v0.10.1).
func TestAllocs(t *testing.T) {
	h := http.Header{}
	if n := testing.AllocsPerRun(100, func() { _ = tracectx.Start(h, 1) }); n > 1 {
		t.Errorf("tracectx.Start: %v allocations, want 1", n)
	}
	s := &Sink{cost: func(event.Event) (float64, bool) { return 0.01, true }}
	e := benchEvent()
	n := testing.AllocsPerRun(100, func() {
		sp := s.span(e)
		_ = attemptSpan(sp, e.Extra.Attempts[0])
		_ = record(e, sp, true)
	})
	if n > 5 {
		t.Errorf("span, attempt and record: %v allocations, want at most 5", n)
	}
}
