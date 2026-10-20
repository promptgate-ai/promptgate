// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"strings"
	"testing"
	"time"
)

func TestFormat(t *testing.T) {
	for got, want := range map[string]string{
		count(0): "0", count(999): "999", count(1204): "1,204", count(-1234567): "-1,234,567",
		usd(0): "$0.00", usd(0.004): "<$0.01", usd(4.2): "$4.20", usd(1234.5): "$1,235",
		millis(0): "—", millis(84 * time.Millisecond): "84 ms", millis(420 * time.Microsecond): "0.4 ms", millis(30 * time.Microsecond): "<0.1 ms", millis(1250 * time.Millisecond): "1.2 s", millis(90 * time.Second): "1m30s",
		percent(0): "0%", percent(0.0004): "<0.1%", percent(0.042): "4.2%", percent(0.5): "50%",
		delta(1, 0): "", delta(112, 100): "+12%", delta(97, 100): "-3%", delta(100.2, 100): "±0%",
		uptime(8 * time.Minute): "8 min", uptime(5*time.Hour + 12*time.Minute): "5 h 12 min", uptime(76 * time.Hour): "3 d 4 h",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	now := time.Now()
	for d, want := range map[time.Duration]string{time.Second: "just now", 5 * time.Minute: "5 min ago", 3 * time.Hour: "3 h ago", 72 * time.Hour: "3 days ago"} {
		if got := since(now.Add(-d), now); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}

func TestBarChart(t *testing.T) {
	svg := string(barChart("Req <x>", halfChart, []bar{
		{Value: 10, Alert: 3, Title: `a "b" <c>`, Tick: "06:00"},
		{Value: 0},
		{Value: 0.001, Title: "tiny"},
	}, func(v float64) string { return count(int64(v)) }))
	for _, want := range []string{`aria-label="Req &lt;x&gt;"`, `<title>a &#34;b&#34; &lt;c&gt;</title>`, `class="bar alert"`,
		">06:00</text>", ">10</text>"} {
		if !strings.Contains(svg, want) {
			t.Errorf("missing %q in %s", want, svg)
		}
	}
	if n := strings.Count(svg, `class="bar"`); n != 2 {
		t.Errorf("bars drawn: %d (zero draws none, tiny stays visible)", n)
	}
	if strings.Contains(svg, "style=") {
		t.Error("no inline styles")
	}
	if empty := string(barChart("x", wideChart, nil, usd)); !strings.Contains(empty, "</svg>") || strings.Contains(empty, "<text") {
		t.Errorf("empty chart: %s", empty)
	}
}

func TestMeter(t *testing.T) {
	for _, c := range []struct {
		share      float64
		tone, want string
	}{{0.5, "warn", `class="fill warn" width="50.0"`}, {1.7, "err", `width="100.0"`}, {-1, "x", `class="fill accent" width="0.0"`}} {
		if got := string(meter(c.share, c.tone)); !strings.Contains(got, c.want) {
			t.Errorf("%v %s: %s", c.share, c.tone, got)
		}
	}
}
