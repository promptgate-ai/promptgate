// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package anomaly spots AI Gateway endpoints that behave unlike their
// own past: error rate, p95 latency or spend of the last five minutes
// far above the endpoint's usual five minutes of the last week. It reads
// the per-minute stats the request log keeps; requests pay nothing.
package anomaly

import (
	"math"
	"slices"
	"time"
)

// Width is the length of one bucket.
const Width = 5 * time.Minute

// Bucket is one endpoint's traffic in one Width.
type Bucket struct {
	Start            time.Time
	Requests, Errors int64
	CostUSD          float64
	// P95 is the latency of successful requests (0 without any).
	P95       time.Duration
	Successes int64
}

// Signals.
const (
	ErrorRate  = "error_rate"
	LatencyP95 = "latency_p95"
	Spend      = "spend"
)

// Finding is one signal of one bucket far above its baseline.
type Finding struct {
	Endpoint, Signal string
	Bucket           time.Time
	Value, Median    float64
	Threshold        float64
	Requests         int64
}

// Rules tune detection.
type Rules struct {
	// MinRequests a bucket needs to be judged (and to count in a
	// baseline).
	MinRequests int64
	// Sensitivity is how many (scaled) MADs above the median count as
	// anomalous; higher is calmer.
	Sensitivity float64
	// MinBaseline is how many past buckets a baseline needs.
	MinBaseline int
}

// DefaultRules are v1's thresholds.
var DefaultRules = Rules{MinRequests: 5, Sensitivity: 3.5, MinBaseline: 6}

// Detect judges current against history (earlier buckets of the same
// endpoint). Only rises are anomalies: fewer errors are good news.
func Detect(endpoint string, current Bucket, history []Bucket, r Rules) []Finding {
	if current.Requests < r.MinRequests {
		return nil
	}
	type signal struct {
		name  string
		value func(Bucket) (float64, bool)
		floor func(median float64) float64
	}
	signals := []signal{
		{ErrorRate, func(b Bucket) (float64, bool) {
			return float64(b.Errors) / float64(b.Requests), b.Requests >= r.MinRequests
		}, func(float64) float64 { return 0.05 }},
		{LatencyP95, func(b Bucket) (float64, bool) {
			return b.P95.Seconds(), b.Successes >= r.MinRequests
		}, func(m float64) float64 { return max(0.1*m, 0.05) }},
		{Spend, func(b Bucket) (float64, bool) {
			return b.CostUSD, b.Requests >= r.MinRequests
		}, func(m float64) float64 { return max(0.25*m, 0.01) }},
	}
	var out []Finding
	for _, s := range signals {
		v, ok := s.value(current)
		if !ok {
			continue
		}
		var past []float64
		for _, b := range history {
			if pv, ok := s.value(b); ok {
				past = append(past, pv)
			}
		}
		if len(past) < r.MinBaseline {
			continue
		}
		med, mad := medianMAD(past)
		limit := med + r.Sensitivity*max(1.4826*mad, s.floor(med))
		if v > limit {
			out = append(out, Finding{Endpoint: endpoint, Signal: s.name, Bucket: current.Start,
				Value: v, Median: med, Threshold: limit, Requests: current.Requests})
		}
	}
	return out
}

// medianMAD returns the median and the median absolute deviation.
func medianMAD(xs []float64) (median, mad float64) {
	s := slices.Clone(xs)
	slices.Sort(s)
	median = mid(s)
	for i, x := range s {
		s[i] = math.Abs(x - median)
	}
	slices.Sort(s)
	return median, mid(s)
}

func mid(s []float64) float64 {
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}
