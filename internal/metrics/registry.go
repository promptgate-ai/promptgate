// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package metrics exports gateway metrics in the Prometheus text format.
//
// It is a small, dependency-free implementation: counters and
// histograms are updated by one collector goroutine, off the request
// path, and rendered on scrape. Gauges are computed at scrape time.
package metrics

import (
	"strings"
	"sync"
)

type kind uint8

const (
	kindCounter kind = iota
	kindGauge
	kindHistogram
)

func (k kind) String() string {
	switch k {
	case kindCounter:
		return "counter"
	case kindGauge:
		return "gauge"
	}
	return "histogram"
}

// overflow replaces every label value of series beyond the cap.
const overflow = "_overflow"

// sep joins label values into a map key; it can't occur in UTF-8 text.
const sep = "\xff"

type series struct {
	labels []string
	value  float64  // counter and gauge
	counts []uint64 // histogram: per bucket, not cumulative
	sum    float64
	count  uint64
}

// family is one metric name with all its label combinations.
type family struct {
	name, help string
	kind       kind
	labels     []string
	buckets    []float64
	series     map[string]*series
	overflowed bool
}

// registry holds the families. Writers and the scrape share one mutex;
// there is a single writer, so it is rarely contended.
type registry struct {
	mu         sync.Mutex
	max        int
	families   []*family
	onOverflow func(name string)
	scratch    []byte // series key buffer, reused under mu
}

func newRegistry(maxSeries int, onOverflow func(string)) *registry {
	return &registry{max: maxSeries, onOverflow: onOverflow}
}

func (r *registry) add(name, help string, k kind, buckets []float64, labels ...string) *family {
	f := &family{name: name, help: help, kind: k, labels: labels, buckets: buckets, series: map[string]*series{}}
	r.families = append(r.families, f)
	return f
}

// get returns the series for values, creating it within the cap. The
// caller holds r.mu.
func (r *registry) get(f *family, values ...string) *series {
	r.scratch = r.scratch[:0]
	for i, v := range values {
		if i > 0 {
			r.scratch = append(r.scratch, sep...)
		}
		r.scratch = append(r.scratch, v...)
	}
	if s := f.series[string(r.scratch)]; s != nil { // no allocation on lookup
		return s
	}
	key := string(r.scratch)
	if len(f.series) >= r.max {
		if !f.overflowed && r.onOverflow != nil {
			r.onOverflow(f.name)
		}
		f.overflowed = true
		values = make([]string, len(values))
		for i := range values {
			values[i] = overflow
		}
		key = strings.Join(values, sep)
		if s := f.series[key]; s != nil {
			return s
		}
	}
	s := &series{labels: append([]string(nil), values...)}
	if f.kind == kindHistogram {
		s.counts = make([]uint64, len(f.buckets)+1) // last is +Inf
	}
	f.series[key] = s
	return s
}

// inc adds v to a counter.
func (r *registry) inc(f *family, v float64, values ...string) {
	r.get(f, values...).value += v
}

// observe records v in a histogram.
func (r *registry) observe(f *family, v float64, values ...string) {
	s := r.get(f, values...)
	i := len(f.buckets)
	for j, b := range f.buckets {
		if v <= b {
			i = j
			break
		}
	}
	s.counts[i]++
	s.sum += v
	s.count++
}

// set stores a gauge value.
func (r *registry) set(f *family, v float64, values ...string) {
	r.get(f, values...).value = v
}

// reset drops every series of a gauge family before it is recomputed.
func (f *family) reset() {
	clear(f.series)
	f.overflowed = false
}
