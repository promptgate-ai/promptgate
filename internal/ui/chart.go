// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"html"
	"html/template"
	"strings"
)

// bar is one column of a bar chart.
type bar struct {
	Value float64
	Alert float64 // the part of Value drawn in the error colour
	Title string  // shown on hover
	Tick  string  // label under the bar; "" for none
}

// Chart geometry in viewBox units; the SVG scales to its container.
// Charts across the full page width use wideChart, so labels keep the
// size of half-width ones.
const (
	halfChart = 720.0
	wideChart = 1440.0
	chartH    = 180.0
	plotTop   = 18.0
	plotBot   = 150.0
	tickY     = 170.0
	barFill   = 0.72 // share of a slot the bar covers
	minBarPix = 1.5  // a non-zero value stays visible
)

// barChart draws bars as an SVG, server-side: no script, no library,
// styled by CSS classes (the CSP allows no inline styles). top labels
// the highest value, e.g. with usd or count.
func barChart(label string, width float64, bars []bar, top func(float64) string) template.HTML {
	chartW := width
	var b strings.Builder
	maxV := 0.0
	for _, x := range bars {
		maxV = max(maxV, x.Value)
	}
	fmt.Fprintf(&b, `<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, chartW, chartH, html.EscapeString(label))
	for _, f := range []float64{0, 0.5, 1} {
		y := plotBot - f*(plotBot-plotTop)
		fmt.Fprintf(&b, `<line class="grid" x1="0" x2="%.0f" y1="%.1f" y2="%.1f"/>`, chartW, y, y)
	}
	if maxV > 0 {
		fmt.Fprintf(&b, `<text class="axis" x="0" y="%.0f">%s</text>`, plotTop-4, html.EscapeString(top(maxV)))
	}
	if n := len(bars); n > 0 {
		slot := chartW / float64(n)
		w := slot * barFill
		for i, x := range bars {
			cx := slot*float64(i) + (slot-w)/2
			b.WriteString(`<g>`)
			if x.Title != "" {
				fmt.Fprintf(&b, `<title>%s</title>`, html.EscapeString(x.Title))
			}
			// A transparent full-height target makes small bars easy to hover.
			fmt.Fprintf(&b, `<rect class="hit" x="%.1f" y="%.0f" width="%.1f" height="%.0f"/>`, slot*float64(i), plotTop, slot, plotBot-plotTop)
			if h := height(x.Value, maxV); h > 0 {
				fmt.Fprintf(&b, `<rect class="bar" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx, plotBot-h, w, h)
				if a := height(min(x.Alert, x.Value), maxV); a > 0 {
					fmt.Fprintf(&b, `<rect class="bar alert" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx, plotBot-a, w, a)
				}
			}
			b.WriteString(`</g>`)
			if x.Tick != "" {
				fmt.Fprintf(&b, `<text class="axis" x="%.1f" y="%.0f" text-anchor="middle">%s</text>`, cx+w/2, tickY, html.EscapeString(x.Tick))
			}
		}
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String()) //nolint:gosec // every value is escaped or numeric
}

// height maps a value onto the plot, keeping non-zero values visible.
func height(v, maxV float64) float64 {
	if v <= 0 || maxV <= 0 {
		return 0
	}
	return max(minBarPix, v/maxV*(plotBot-plotTop))
}

// meter draws a horizontal bar filled to share (0–1) in a tone (ok,
// warn, err, or "" for the accent).
func meter(share float64, tone string) template.HTML {
	share = min(1, max(0, share))
	return template.HTML(fmt.Sprintf( //nolint:gosec // numeric and a fixed class
		`<svg class="meter" viewBox="0 0 100 6" preserveAspectRatio="none" aria-hidden="true">`+
			`<rect class="track" width="100" height="6" rx="1"/><rect class="fill %s" width="%.1f" height="6" rx="1"/></svg>`,
		toneClass(tone), share*100))
}

func toneClass(t string) string {
	switch t {
	case "ok", "warn", "err":
		return t
	}
	return "accent"
}
