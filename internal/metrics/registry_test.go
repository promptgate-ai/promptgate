// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, r *registry) string {
	t.Helper()
	var b bytes.Buffer
	if err := r.write(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestCounterAndGauge(t *testing.T) {
	r := newRegistry(10, nil)
	c := r.add("x_total", "Things.\nMore \\ text.", kindCounter, nil, "a", "b")
	g := r.add("y", "A gauge.", kindGauge, nil)
	r.add("empty_total", "Never set.", kindCounter, nil, "a")
	r.inc(c, 1, "z", "1")
	r.inc(c, 2.5, "z", "1")
	r.inc(c, 1, "a\"b\\c\nd", "2")
	r.set(g, 7)
	want := `# HELP x_total Things.\nMore \\ text.
# TYPE x_total counter
x_total{a="a\"b\\c\nd",b="2"} 1
x_total{a="z",b="1"} 3.5
# HELP y A gauge.
# TYPE y gauge
y 7
`
	if got := render(t, r); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	g.reset()
	if strings.Contains(render(t, r), "y 7") {
		t.Error("reset gauge still rendered")
	}
}

func TestHistogram(t *testing.T) {
	r := newRegistry(10, nil)
	h := r.add("d_seconds", "Latency.", kindHistogram, []float64{0.1, 1}, "p")
	for _, v := range []float64{0.05, 0.1, 0.5, 3} {
		r.observe(h, v, "x")
	}
	want := `# HELP d_seconds Latency.
# TYPE d_seconds histogram
d_seconds_bucket{p="x",le="0.1"} 2
d_seconds_bucket{p="x",le="1"} 3
d_seconds_bucket{p="x",le="+Inf"} 4
d_seconds_sum{p="x"} 3.65
d_seconds_count{p="x"} 4
`
	if got := render(t, r); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	u := r.add("u_seconds", "Unlabelled.", kindHistogram, []float64{1})
	r.observe(u, 2)
	if got := render(t, r); !strings.Contains(got, `u_seconds_bucket{le="1"} 0`) || !strings.Contains(got, "u_seconds_count 1") {
		t.Errorf("unlabelled histogram:\n%s", got)
	}
}

func TestSeriesCap(t *testing.T) {
	var warned []string
	r := newRegistry(2, func(name string) { warned = append(warned, name) })
	c := r.add("m_total", "Capped.", kindCounter, nil, "model", "key")
	for _, m := range []string{"a", "b", "c", "d", "a"} {
		r.inc(c, 1, m, "k")
	}
	got := render(t, r)
	// a and b fit; c and d share the overflow series, which may exceed
	// the cap by one so nothing is lost.
	for _, line := range []string{`m_total{model="a",key="k"} 2`, `m_total{model="b",key="k"} 1`,
		`m_total{model="_overflow",key="_overflow"} 2`} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %s in\n%s", line, got)
		}
	}
	if len(warned) != 1 || warned[0] != "m_total" {
		t.Errorf("overflow warnings: %v", warned)
	}
}
