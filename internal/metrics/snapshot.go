// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"slices"
	"time"
)

// Family is one metric as it stands, for exporters other than the
// scrape (OTLP): the same values a scrape would show at this moment.
type Family struct {
	Name, Help string
	Kind       string    // counter, gauge or histogram
	Buckets    []float64 // histogram bounds; the last bucket is +Inf
	Series     []Series
}

// Series is one label combination.
type Series struct {
	Labels [][2]string // name, value
	Value  float64     // counter, gauge
	Counts []uint64    // histogram: per bucket, not cumulative
	Sum    float64
	Count  uint64
}

// Snapshot copies every metric, scrape-time gauges refreshed, and says
// since when the counters count.
func (c *Collector) Snapshot() (since time.Time, fams []Family) {
	c.reg.mu.Lock()
	defer c.reg.mu.Unlock()
	c.refreshGauges()
	for _, f := range c.reg.families {
		if len(f.series) == 0 {
			continue
		}
		out := Family{Name: f.name, Help: f.help, Kind: f.kind.String(), Buckets: f.buckets}
		keys := make([]string, 0, len(f.series))
		for k := range f.series {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			s := f.series[k]
			labels := make([][2]string, len(f.labels))
			for i, name := range f.labels {
				labels[i] = [2]string{name, s.labels[i]}
			}
			out.Series = append(out.Series, Series{Labels: labels, Value: s.value, Counts: slices.Clone(s.counts),
				Sum: s.sum, Count: s.count})
		}
		fams = append(fams, out)
	}
	return c.start, fams
}
