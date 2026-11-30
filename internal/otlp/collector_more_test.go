// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCollectorMetricsAndLogs sends a counter, a gauge, a histogram and
// a log record to a real collector (see TestCollector) and reads back
// what it understood.
func TestCollectorMetricsAndLogs(t *testing.T) {
	endpoint, out := os.Getenv("PROMPTGATE_OTLP_COLLECTOR"), os.Getenv("PROMPTGATE_OTLP_OUT")
	if endpoint == "" || out == "" {
		t.Skip("no collector: set PROMPTGATE_OTLP_COLLECTOR and PROMPTGATE_OTLP_OUT")
	}
	since := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	now := since.Add(time.Hour)
	for _, proto := range []string{Protobuf, JSON} {
		mark := "m-" + strings.ReplaceAll(proto, "/", "-")
		e := New(Options{Endpoint: endpoint, Protocol: proto, Resource: Resource{Attrs: []Attr{Str("test.mark", mark)}},
			Scope: Scope{Name: "promptgate"}})
		err := e.Metrics([]Metric{
			{Name: "promptgate_requests_total", Description: "Requests.", Kind: Counter, Start: since, Time: now,
				Points: []Point{{Attrs: []Attr{Str("provider", "openai")}, Value: 42}, {Attrs: []Attr{Str("provider", "groq")}, Value: 0}}},
			{Name: "promptgate_requests_in_flight", Kind: Gauge, Time: now, Points: []Point{{Value: 3}}},
			{Name: "promptgate_request_duration_seconds", Unit: "s", Kind: Histogram, Bounds: []float64{0.1, 1}, Start: since, Time: now,
				Points: []Point{{Counts: []uint64{2, 1, 0}, Sum: 0.9, Count: 3}}},
		})
		if err != nil {
			t.Fatalf("%s metrics: %v", proto, err)
		}
		e.Log(LogRecord{Time: now, Severity: SeverityWarn, Body: "POST /v1/messages 529", Event: "promptgate.request",
			Attrs: []Attr{Str("gen_ai.request.model", "claude")}, Trace: TraceID{1}, Span: SpanID{2}})
		e.Close(5 * time.Second)
		if st := e.LogStats(); st.Sent != 1 {
			t.Fatalf("%s logs: %+v", proto, st)
		}
		got := waitForLine(t, out, mark, `"resourceMetrics"`)
		for _, want := range []string{`"name":"promptgate_requests_total"`, `"asDouble":42`, `"isMonotonic":true`,
			`"aggregationTemporality":2`, `"startTimeUnixNano":"1796036400000000000"`, `"timeUnixNano":"1796040000000000000"`,
			`"gauge":{"dataPoints":[{"asDouble":3`, `"bucketCounts":["2","1","0"]`,
			`"explicitBounds":[0.1,1]`, `"count":"3"`, `"sum":0.9`, `"unit":"s"`, `"stringValue":"groq"`} {
			if !strings.Contains(got, want) {
				t.Errorf("%s metrics: no %s in\n%s", proto, want, got)
			}
		}
		logs := waitForLine(t, out, mark, `"resourceLogs"`)
		for _, want := range []string{`"severityNumber":13`, `"severityText":"WARN"`, `"body":{"stringValue":"POST /v1/messages 529"}`,
			`"eventName":"promptgate.request"`, `"traceId":"01000000000000000000000000000000"`, `"spanId":"0200000000000000"`} {
			if !strings.Contains(logs, want) {
				t.Errorf("%s logs: no %s in\n%s", proto, want, logs)
			}
		}
	}
}

// waitForLine returns the collector's output line holding both marks,
// normalised by a JSON round trip.
func waitForLine(t *testing.T, path, mark, kind string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			if line := sc.Text(); strings.Contains(line, mark) && strings.Contains(line, kind) {
				f.Close()
				var v any
				_ = json.Unmarshal([]byte(line), &v)
				b, _ := json.Marshal(v)
				return string(b)
			}
		}
		f.Close()
	}
	t.Fatalf("no %s line marked %s in %s", kind, mark, path)
	return ""
}
