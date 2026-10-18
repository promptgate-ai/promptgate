// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"testing"
)

// BenchmarkObserve is the cost on the request goroutine: one queue send.
func BenchmarkObserve(b *testing.B) {
	c := New(Options{Buckets: []float64{0.1, 1, 10}, MaxSeries: 100})
	defer c.Close()
	e := served("claude", "ci", 200, `{"usage":{"input_tokens":100,"output_tokens":20}}`)
	b.ReportAllocs()
	for b.Loop() {
		c.Observe(e)
	}
}

// BenchmarkRecord is the collector goroutine's work per request.
func BenchmarkRecord(b *testing.B) {
	c := New(Options{Buckets: []float64{0.1, 1, 10}, MaxSeries: 100})
	defer c.Close()
	e := served("claude", "ci", 200, `{"usage":{"input_tokens":100,"output_tokens":20}}`)
	b.ReportAllocs()
	for b.Loop() {
		c.record(e)
	}
}
