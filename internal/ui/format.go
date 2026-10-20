// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

// count writes 1204 as "1,204".
func count(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := n < 0
	if neg {
		s = s[1:]
	}
	out := make([]byte, 0, len(s)+len(s)/3)
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// usd writes an amount the way people read it: cents below $1,000,
// whole dollars above, "<$0.01" for crumbs.
func usd(v float64) string {
	switch {
	case v == 0:
		return "$0.00"
	case v > 0 && v < 0.01:
		return "<$0.01"
	case v >= 1000:
		return "$" + count(int64(math.Round(v)))
	}
	return fmt.Sprintf("$%.2f", v)
}

// millis writes a latency: "0.4 ms", "84 ms", "1.2 s"; "—" when unknown.
func millis(d time.Duration) string {
	switch {
	case d <= 0:
		return "—"
	case d < 100*time.Microsecond:
		return "<0.1 ms"
	case d < 10*time.Millisecond:
		return fmt.Sprintf("%.1f ms", float64(d)/float64(time.Millisecond))
	case d < time.Second:
		return fmt.Sprintf("%d ms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
	return d.Round(time.Second).String()
}

// percent writes a share (0.042 → "4.2%").
func percent(share float64) string {
	p := share * 100
	switch {
	case p == 0:
		return "0%"
	case p < 0.1:
		return "<0.1%"
	case p < 10:
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

// delta compares a value with its predecessor: "+12%", "-3%"; "" when
// there is nothing to compare with.
func delta(now, before float64) string {
	if before <= 0 {
		return ""
	}
	d := (now - before) / before * 100
	if math.Abs(d) < 0.5 {
		return "±0%"
	}
	return fmt.Sprintf("%+.0f%%", d)
}

// since writes how long ago something happened, coarsely.
func since(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// uptime writes a running time: "3 d 4 h", "5 h 12 min", "8 min".
func uptime(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%d d %d h", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}
