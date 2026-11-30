// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"encoding/hex"
	"encoding/json/v2"
	"strconv"
	"time"
)

// SpanKind is how a span relates to others (trace.proto Span.SpanKind).
type SpanKind int

// Span kinds.
const (
	KindInternal SpanKind = 1
	KindServer   SpanKind = 2
	KindClient   SpanKind = 3
)

// StatusCode is a span's outcome (trace.proto Status.StatusCode).
type StatusCode int

// Status codes: unset means it went as expected without saying so.
const (
	StatusUnset StatusCode = 0
	StatusOK    StatusCode = 1
	StatusError StatusCode = 2
)

// TraceID and SpanID are W3C trace context ids.
type (
	TraceID [16]byte
	SpanID  [8]byte
)

// IsZero reports an id that wasn't set.
func (t TraceID) IsZero() bool { return t == TraceID{} }
func (s SpanID) IsZero() bool  { return s == SpanID{} }

// Span is one operation: a request, or an attempt at an upstream.
type Span struct {
	Trace      TraceID
	ID, Parent SpanID // Parent zero: a root span
	TraceState string
	Name       string
	Kind       SpanKind
	Start, End time.Time
	Attrs      []Attr
	Events     []SpanEvent
	Status     StatusCode
	Message    string // why, with StatusError
}

// SpanEvent is something that happened during a span, e.g. a guardrail
// finding.
type SpanEvent struct {
	Time  time.Time
	Name  string
	Attrs []Attr
}

// trace.proto: ExportTraceServiceRequest{resource_spans=1};
// ResourceSpans{resource=1, scope_spans=2}; ScopeSpans{scope=1,
// spans=2}; Span{trace_id=1, span_id=2, trace_state=3,
// parent_span_id=4, name=5, kind=6, start_time_unix_nano=7 (fixed64),
// end_time_unix_nano=8 (fixed64), attributes=9, events=11, status=15};
// Span.Event{time_unix_nano=1 (fixed64), name=2, attributes=3};
// Status{message=2, code=3}.

// EncodeTraces is an ExportTraceServiceRequest in protobuf.
func EncodeTraces(r Resource, s Scope, spans []Span) []byte {
	p := &pb{b: make([]byte, 0, 256*len(spans)+128)}
	p.message(1, func(p *pb) {
		p.resource(1, r)
		p.message(2, func(p *pb) {
			p.scope(1, s)
			for i := range spans {
				p.message(2, func(p *pb) { p.span(&spans[i]) })
			}
		})
	})
	return p.b
}

func (p *pb) span(s *Span) {
	p.bytes(1, s.Trace[:])
	p.bytes(2, s.ID[:])
	p.string(3, s.TraceState)
	if !s.Parent.IsZero() {
		p.bytes(4, s.Parent[:])
	}
	p.string(5, s.Name)
	p.uint(6, uint64(s.Kind))
	p.fixed64(7, nanos(s.Start))
	p.fixed64(8, nanos(s.End))
	p.attrs(9, s.Attrs)
	for _, e := range s.Events {
		p.message(11, func(p *pb) {
			p.fixed64(1, nanos(e.Time))
			p.string(2, e.Name)
			p.attrs(3, e.Attrs)
		})
	}
	if s.Status != StatusUnset || s.Message != "" {
		p.message(15, func(p *pb) {
			p.string(2, s.Message)
			p.uint(3, uint64(s.Status))
		})
	}
}

// EncodeTracesJSON is the same request in OTLP/JSON.
func EncodeTracesJSON(r Resource, s Scope, spans []Span) ([]byte, error) {
	list := make([]any, 0, len(spans))
	for i := range spans {
		list = append(list, jsonSpan(&spans[i]))
	}
	return json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   jsonResource(r),
		"scopeSpans": []any{map[string]any{"scope": jsonScope(s), "spans": list}},
	}}}, json.Deterministic(true))
}

func jsonSpan(s *Span) map[string]any {
	m := map[string]any{
		"traceId": hex.EncodeToString(s.Trace[:]), "spanId": hex.EncodeToString(s.ID[:]),
		"name": s.Name, "kind": int(s.Kind),
		"startTimeUnixNano": strconv.FormatUint(nanos(s.Start), 10),
		"endTimeUnixNano":   strconv.FormatUint(nanos(s.End), 10),
		"attributes":        jsonAttrs(s.Attrs),
	}
	if !s.Parent.IsZero() {
		m["parentSpanId"] = hex.EncodeToString(s.Parent[:])
	}
	if s.TraceState != "" {
		m["traceState"] = s.TraceState
	}
	if len(s.Events) > 0 {
		evs := make([]any, 0, len(s.Events))
		for _, e := range s.Events {
			evs = append(evs, map[string]any{"timeUnixNano": strconv.FormatUint(nanos(e.Time), 10),
				"name": e.Name, "attributes": jsonAttrs(e.Attrs)})
		}
		m["events"] = evs
	}
	if s.Status != StatusUnset || s.Message != "" {
		m["status"] = map[string]any{"code": int(s.Status), "message": s.Message}
	}
	return m
}

func nanos(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	return uint64(t.UnixNano())
}
