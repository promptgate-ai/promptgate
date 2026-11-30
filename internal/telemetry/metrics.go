// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package telemetry

import (
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/otlp"
)

// pushMetrics sends the metrics every interval, and once more on Close
// so the last counts aren't lost.
func (s *Sink) pushMetrics(snapshot func() (time.Time, []metrics.Family), every time.Duration) {
	defer close(s.stopped)
	tick := time.NewTicker(every)
	defer tick.Stop()
	push := func() {
		since, fams := snapshot()
		ms := toOTLP(since, time.Now(), fams)
		if err := s.exp.Metrics(ms); err != nil {
			s.failed.Add(int64(len(ms)))
			return
		}
		s.pushed.Add(int64(len(ms)))
	}
	for {
		select {
		case <-tick.C:
			push()
		case <-s.quit:
			push()
			return
		}
	}
}

// toOTLP turns the Prometheus families into OTLP metrics with the same
// names and labels, so dashboards built on either find the same series:
// counters become cumulative monotonic sums, histograms keep their
// buckets.
func toOTLP(since, now time.Time, fams []metrics.Family) []otlp.Metric {
	out := make([]otlp.Metric, 0, len(fams))
	for _, f := range fams {
		m := otlp.Metric{Name: f.Name, Description: f.Help, Unit: unit(f.Name), Start: since, Time: now}
		switch f.Kind {
		case "counter":
			m.Kind = otlp.Counter
		case "gauge":
			m.Kind = otlp.Gauge
		default:
			m.Kind, m.Bounds = otlp.Histogram, f.Buckets
		}
		for _, s := range f.Series {
			attrs := make([]otlp.Attr, len(s.Labels))
			for i, l := range s.Labels {
				attrs[i] = otlp.Str(l[0], l[1])
			}
			m.Points = append(m.Points, otlp.Point{Attrs: attrs, Value: s.Value, Counts: s.Counts, Sum: s.Sum, Count: s.Count})
		}
		out = append(out, m)
	}
	return out
}

// unit reads the unit off a Prometheus name, in UCUM as OTLP wants it.
func unit(name string) string {
	switch {
	case strings.HasSuffix(name, "_seconds"):
		return "s"
	case strings.HasSuffix(name, "_bytes"):
		return "By"
	}
	return ""
}
