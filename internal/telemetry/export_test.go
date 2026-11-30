// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package telemetry

import (
	"errors"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/otlp"
)

func TestToOTLP(t *testing.T) {
	since, now := time.Unix(100, 0), time.Unix(200, 0)
	ms := toOTLP(since, now, []metrics.Family{
		{Name: "promptgate_requests_total", Help: "Requests.", Kind: "counter",
			Series: []metrics.Series{{Labels: [][2]string{{"provider", "openai"}}, Value: 4}}},
		{Name: "promptgate_requests_in_flight", Kind: "gauge", Series: []metrics.Series{{Value: 2}}},
		{Name: "promptgate_request_duration_seconds", Kind: "histogram", Buckets: []float64{0.5},
			Series: []metrics.Series{{Counts: []uint64{1, 2}, Sum: 3.2, Count: 3}}},
	})
	if len(ms) != 3 || ms[0].Kind != otlp.Counter || ms[0].Description != "Requests." || ms[0].Points[0].Value != 4 ||
		ms[0].Points[0].Attrs[0].Key != "provider" || ms[0].Points[0].Attrs[0].Value() != "openai" || !ms[0].Start.Equal(since) || !ms[0].Time.Equal(now) ||
		ms[1].Kind != otlp.Gauge || ms[2].Kind != otlp.Histogram || ms[2].Unit != "s" || ms[2].Bounds[0] != 0.5 ||
		ms[2].Points[0].Count != 3 || ms[2].Points[0].Counts[1] != 2 {
		t.Errorf("%+v", ms)
	}
}

func TestLogRecord(t *testing.T) {
	sp := otlp.Span{Trace: otlp.TraceID{1}, ID: otlp.SpanID{2}, Attrs: []otlp.Attr{otlp.Str("gen_ai.request.model", "m")}}
	at := time.Unix(100, 0)
	for _, c := range []struct {
		e      event.Event
		traced bool
		sev    otlp.Severity
		body   string
	}{
		{event.Event{Time: at, Route: "/v1/messages", Status: 200, Provider: "anthropic", Model: "c", Duration: 1500 * time.Millisecond},
			true, otlp.SeverityInfo, "/v1/messages 200 anthropic/c 1500ms"},
		{event.Event{Time: at, Route: "/v1/messages", Status: 422, Err: errors.New("guardrail")}, false, otlp.SeverityWarn,
			"/v1/messages 422 0ms — guardrail"},
		{event.Event{Time: at, Route: "/v1/messages", Status: 502}, true, otlp.SeverityError, "/v1/messages 502 0ms"},
	} {
		r := record(c.e, sp, c.traced)
		if r.Severity != c.sev || r.Body != c.body || r.Event != "promptgate.request" || !r.Time.Equal(at) || len(r.Attrs) != 1 ||
			(r.Trace == otlp.TraceID{1}) != c.traced {
			t.Errorf("%+v", r)
		}
	}
}
