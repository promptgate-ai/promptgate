// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"encoding/hex"
	"encoding/json/v2"
	"strconv"
	"time"
)

// Severity is a log record's severity number (logs.proto).
type Severity int

// Severities used.
const (
	SeverityInfo  Severity = 9
	SeverityWarn  Severity = 13
	SeverityError Severity = 17
)

// LogRecord is one log entry, linked to a span when Trace is set.
type LogRecord struct {
	Time     time.Time
	Severity Severity
	Body     string
	Event    string // event_name, e.g. promptgate.request
	Attrs    []Attr
	Trace    TraceID
	Span     SpanID
}

// logs.proto: ExportLogsServiceRequest{resource_logs=1};
// ResourceLogs{resource=1, scope_logs=2}; ScopeLogs{scope=1,
// log_records=2}; LogRecord{time_unix_nano=1 (fixed64),
// severity_number=2, severity_text=3, body=5 (AnyValue), attributes=6,
// trace_id=9, span_id=10, observed_time_unix_nano=11 (fixed64),
// event_name=12}.

// EncodeLogs is an ExportLogsServiceRequest in protobuf.
func EncodeLogs(r Resource, s Scope, recs []LogRecord) []byte {
	p := &pb{b: make([]byte, 0, 256*len(recs)+128)}
	p.message(1, func(p *pb) {
		p.resource(1, r)
		p.message(2, func(p *pb) {
			p.scope(1, s)
			for i := range recs {
				p.message(2, func(p *pb) { p.logRecord(&recs[i]) })
			}
		})
	})
	return p.b
}

func (p *pb) logRecord(l *LogRecord) {
	p.fixed64(1, nanos(l.Time))
	p.uint(2, uint64(l.Severity))
	p.string(3, severityText(l.Severity))
	p.message(5, func(p *pb) { p.stringValue(l.Body) })
	p.attrs(6, l.Attrs)
	if !l.Trace.IsZero() {
		p.bytes(9, l.Trace[:])
		p.bytes(10, l.Span[:])
	}
	p.fixed64(11, nanos(l.Time))
	p.string(12, l.Event)
}

// EncodeLogsJSON is the same request in OTLP/JSON.
func EncodeLogsJSON(r Resource, s Scope, recs []LogRecord) ([]byte, error) {
	list := make([]any, 0, len(recs))
	for _, l := range recs {
		t := strconv.FormatUint(nanos(l.Time), 10)
		m := map[string]any{"timeUnixNano": t, "observedTimeUnixNano": t, "severityNumber": int(l.Severity),
			"severityText": severityText(l.Severity), "body": jsonValue(Attr{str: l.Body}), "attributes": jsonAttrs(l.Attrs)}
		if l.Event != "" {
			m["eventName"] = l.Event
		}
		if !l.Trace.IsZero() {
			m["traceId"], m["spanId"] = hex.EncodeToString(l.Trace[:]), hex.EncodeToString(l.Span[:])
		}
		list = append(list, m)
	}
	return json.Marshal(map[string]any{"resourceLogs": []any{map[string]any{
		"resource":  jsonResource(r),
		"scopeLogs": []any{map[string]any{"scope": jsonScope(s), "logRecords": list}},
	}}}, json.Deterministic(true))
}

func severityText(s Severity) string {
	switch s {
	case SeverityWarn:
		return "WARN"
	case SeverityError:
		return "ERROR"
	}
	return "INFO"
}
