// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"encoding/binary"
	"encoding/json/v2"
	"math"
	"strconv"
	"time"
)

// MetricKind is how a metric's points are read.
type MetricKind int

// Metric kinds: a counter is a cumulative, monotonic sum.
const (
	Counter MetricKind = iota
	Gauge
	Histogram
)

// Metric is one metric with its points at one moment.
type Metric struct {
	Name, Description, Unit string
	Kind                    MetricKind
	Bounds                  []float64 // histogram: explicit bucket bounds
	Start, Time             time.Time // since when counters count; now
	Points                  []Point
}

// Point is one attribute set's value.
type Point struct {
	Attrs  []Attr
	Value  float64  // counter, gauge
	Counts []uint64 // histogram: per bucket, len(Bounds)+1
	Sum    float64
	Count  uint64
}

// metrics.proto: ExportMetricsServiceRequest{resource_metrics=1};
// ResourceMetrics{resource=1, scope_metrics=2}; ScopeMetrics{scope=1,
// metrics=2}; Metric{name=1, description=2, unit=3, gauge=5, sum=7,
// histogram=9}; Gauge{data_points=1}; Sum{data_points=1,
// aggregation_temporality=2, is_monotonic=3}; Histogram{data_points=1,
// aggregation_temporality=2}; NumberDataPoint{start_time_unix_nano=2,
// time_unix_nano=3, as_double=4, attributes=7}; HistogramDataPoint{
// start_time_unix_nano=2, time_unix_nano=3, count=4 (fixed64), sum=5
// (double), bucket_counts=6 (packed fixed64), explicit_bounds=7 (packed
// double), attributes=9}. AggregationTemporality CUMULATIVE = 2.

const cumulative = 2

// EncodeMetrics is an ExportMetricsServiceRequest in protobuf.
func EncodeMetrics(r Resource, s Scope, ms []Metric) []byte {
	p := &pb{b: make([]byte, 0, 4096)}
	p.message(1, func(p *pb) {
		p.resource(1, r)
		p.message(2, func(p *pb) {
			p.scope(1, s)
			for i := range ms {
				p.message(2, func(p *pb) { p.metric(&ms[i]) })
			}
		})
	})
	return p.b
}

func (p *pb) metric(m *Metric) {
	p.string(1, m.Name)
	p.string(2, m.Description)
	p.string(3, m.Unit)
	switch m.Kind {
	case Gauge:
		p.message(5, func(p *pb) { p.numberPoints(m, false) })
	case Counter:
		p.message(7, func(p *pb) {
			p.numberPoints(m, true)
			p.uint(2, cumulative)
			p.bool(3, true)
		})
	case Histogram:
		p.message(9, func(p *pb) {
			for _, pt := range m.Points {
				p.message(1, func(p *pb) {
					p.fixed64(2, nanos(m.Start))
					p.fixed64(3, nanos(m.Time))
					p.tag(4, wire64) // count and sum are written even when 0
					p.b = binary.LittleEndian.AppendUint64(p.b, pt.Count)
					p.tag(5, wire64)
					p.b = appendFloat(p.b, pt.Sum)
					p.packed(6, len(pt.Counts), func(i int) uint64 { return pt.Counts[i] })
					p.packed(7, len(m.Bounds), func(i int) uint64 { return math.Float64bits(m.Bounds[i]) })
					p.attrs(9, pt.Attrs)
				})
			}
			p.uint(2, cumulative)
		})
	}
}

// numberPoints writes NumberDataPoints; as_double is a oneof, so it is
// written even when 0.
func (p *pb) numberPoints(m *Metric, withStart bool) {
	for _, pt := range m.Points {
		p.message(1, func(p *pb) {
			if withStart {
				p.fixed64(2, nanos(m.Start))
			}
			p.fixed64(3, nanos(m.Time))
			p.tag(4, wire64)
			p.b = appendFloat(p.b, pt.Value)
			p.attrs(7, pt.Attrs)
		})
	}
}

// packed writes a packed repeated 64-bit field.
func (p *pb) packed(field, n int, at func(int) uint64) {
	if n == 0 {
		return
	}
	p.tag(field, wireBytes)
	p.varint(uint64(8 * n))
	for i := range n {
		p.b = binary.LittleEndian.AppendUint64(p.b, at(i))
	}
}

// EncodeMetricsJSON is the same request in OTLP/JSON.
func EncodeMetricsJSON(r Resource, s Scope, ms []Metric) ([]byte, error) {
	list := make([]any, 0, len(ms))
	for i := range ms {
		list = append(list, jsonMetric(&ms[i]))
	}
	return json.Marshal(map[string]any{"resourceMetrics": []any{map[string]any{
		"resource":     jsonResource(r),
		"scopeMetrics": []any{map[string]any{"scope": jsonScope(s), "metrics": list}},
	}}}, json.Deterministic(true))
}

func jsonMetric(m *Metric) map[string]any {
	start, now := strconv.FormatUint(nanos(m.Start), 10), strconv.FormatUint(nanos(m.Time), 10)
	out := map[string]any{"name": m.Name, "description": m.Description, "unit": m.Unit}
	points := make([]any, 0, len(m.Points))
	for _, pt := range m.Points {
		dp := map[string]any{"timeUnixNano": now, "attributes": jsonAttrs(pt.Attrs)}
		switch m.Kind {
		case Histogram:
			counts := make([]string, len(pt.Counts))
			for i, c := range pt.Counts {
				counts[i] = strconv.FormatUint(c, 10)
			}
			dp["startTimeUnixNano"], dp["count"], dp["sum"] = start, strconv.FormatUint(pt.Count, 10), pt.Sum
			dp["bucketCounts"], dp["explicitBounds"] = counts, m.Bounds
		case Counter:
			dp["startTimeUnixNano"], dp["asDouble"] = start, pt.Value
		default:
			dp["asDouble"] = pt.Value
		}
		points = append(points, dp)
	}
	switch m.Kind {
	case Gauge:
		out["gauge"] = map[string]any{"dataPoints": points}
	case Counter:
		out["sum"] = map[string]any{"dataPoints": points, "aggregationTemporality": cumulative, "isMonotonic": true}
	case Histogram:
		out["histogram"] = map[string]any{"dataPoints": points, "aggregationTemporality": cumulative}
	}
	return out
}
