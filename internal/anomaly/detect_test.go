// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anomaly

import (
	"testing"
	"time"
)

// week is a calm baseline: 2 % errors, p95 around 800 ms, about $0.10.
func week() []Bucket {
	var h []Bucket
	for i := range 50 {
		h = append(h, Bucket{Requests: 100, Errors: int64(1 + i%3), Successes: 98,
			P95: time.Duration(780+i%5*10) * time.Millisecond, CostUSD: 0.09 + float64(i%3)*0.01})
	}
	return h
}

func signals(fs []Finding) map[string]bool {
	out := map[string]bool{}
	for _, f := range fs {
		out[f.Signal] = true
	}
	return out
}

func TestDetect(t *testing.T) {
	calm := Bucket{Requests: 100, Errors: 2, Successes: 98, P95: 800 * time.Millisecond, CostUSD: 0.1}
	if fs := Detect("e", calm, week(), DefaultRules); len(fs) != 0 {
		t.Errorf("calm bucket flagged: %+v", fs)
	}
	bad := Bucket{Requests: 100, Errors: 40, Successes: 60, P95: 4 * time.Second, CostUSD: 0.9}
	got := signals(Detect("e", bad, week(), DefaultRules))
	if !got[ErrorRate] || !got[LatencyP95] || !got[Spend] {
		t.Errorf("all three should fire: %v", got)
	}
	// Small rises stay within the floors.
	mild := Bucket{Requests: 100, Errors: 5, Successes: 95, P95: 900 * time.Millisecond, CostUSD: 0.12}
	if fs := Detect("e", mild, week(), DefaultRules); len(fs) != 0 {
		t.Errorf("mild rise flagged: %+v", fs)
	}
	// Better than usual is not an anomaly.
	if fs := Detect("e", Bucket{Requests: 100, Successes: 100, P95: time.Millisecond}, week(), DefaultRules); len(fs) != 0 {
		t.Errorf("improvement flagged: %+v", fs)
	}
}

func TestDetectNeedsData(t *testing.T) {
	bad := Bucket{Requests: 4, Errors: 4}
	if fs := Detect("e", bad, week(), DefaultRules); fs != nil {
		t.Error("too few requests to judge")
	}
	bad.Requests, bad.Errors = 50, 50
	if fs := Detect("e", bad, week()[:5], DefaultRules); fs != nil {
		t.Error("baseline too short")
	}
	// Quiet buckets don't count toward the baseline.
	quiet := make([]Bucket, 40)
	for i := range quiet {
		quiet[i] = Bucket{Requests: 1, Errors: 1}
	}
	if fs := Detect("e", bad, quiet, DefaultRules); fs != nil {
		t.Error("baseline of quiet buckets")
	}
}

func TestMedianMAD(t *testing.T) {
	if m, d := medianMAD([]float64{1, 2, 3, 4, 100}); m != 3 || d != 1 {
		t.Errorf("median %v mad %v", m, d)
	}
	if m, _ := medianMAD([]float64{1, 2, 3, 4}); m != 2.5 {
		t.Errorf("even median %v", m)
	}
}
