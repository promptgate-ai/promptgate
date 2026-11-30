// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"encoding/hex"
	"testing"
	"time"
)

func goldenMetrics() []Metric {
	return []Metric{
		{Name: "c", Kind: Counter, Start: start, Time: start.Add(time.Hour), Points: []Point{{Attrs: []Attr{Str("p", "x")}, Value: 0}}},
		{Name: "g", Kind: Gauge, Time: start, Points: []Point{{Value: 3}}},
		{Name: "h", Unit: "s", Kind: Histogram, Bounds: []float64{0.1, 1}, Start: start, Time: start,
			Points: []Point{{Counts: []uint64{2, 1, 0}, Sum: 0.9, Count: 3}}},
	}
}

func goldenLogs() []LogRecord {
	return []LogRecord{{Time: start, Severity: SeverityWarn, Body: "b", Event: "e", Attrs: []Attr{Str("k", "v")},
		Trace: TraceID{1}, Span: SpanID{2}}}
}

// TestEncodeMetricsAndLogsGolden pins the protobuf the OpenTelemetry
// Collector accepted (TestCollectorMetricsAndLogs, collector v0.139.0).
// A counter at 0 must still carry its value: as_double is a oneof.
func TestEncodeMetricsAndLogsGolden(t *testing.T) {
	for name, c := range map[string]struct{ got, want string }{
		"metrics": {hex.EncodeToString(EncodeMetrics(Resource{}, Scope{Name: "pg"}, goldenMetrics())), goldenMetricsHex},
		"logs":    {hex.EncodeToString(EncodeLogs(Resource{}, Scope{Name: "pg"}, goldenLogs())), goldenLogsHex},
	} {
		if c.got != c.want {
			t.Errorf("%s encoding changed:\n got %s\nwant %s", name, c.got, c.want)
		}
	}
}

const (
	goldenMetricsHex = "0ab6010a0012b1010a040a02706712300a01633a2b0a2511154dc041ddd0ec181915ed787223d4ec182100000000000000003a080a017012030a01781002180112190a01672a140a1219154dc041ddd0ec18210000000000000840125c0a01681a01734a540a5011154dc041ddd0ec1819154dc041ddd0ec1821030000000000000029cdccccccccccec3f32180200000000000000010000000000000000000000000000003a109a9999999999b93f000000000000f03f1002"
	goldenLogsHex    = "0a540a0012500a040a027067124809154dc041ddd0ec18100d1a045741524e2a030a016232080a016b12030a01764a10010000000000000000000000000000005208020000000000000059154dc041ddd0ec18620165"
)
