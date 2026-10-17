// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import "time"

// window is the current calendar day and month in the tracker's time
// zone, as unix seconds [start, end).
type window struct {
	dayStart, dayEnd, monthStart, monthEnd int64
}

func windowAt(t time.Time, loc *time.Location) *window {
	t = t.In(loc)
	y, m, d := t.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, loc)
	month := time.Date(y, m, 1, 0, 0, 0, 0, loc)
	return &window{
		dayStart: day.Unix(), dayEnd: day.AddDate(0, 0, 1).Unix(),
		monthStart: month.Unix(), monthEnd: month.AddDate(0, 1, 0).Unix(),
	}
}

func (w *window) contains(sec int64) bool { return sec >= w.dayStart && sec < w.dayEnd }

// window returns the window containing t, reusing the cached one for the
// current day so the hot path does no calendar arithmetic.
func (t *Tracker) window(at time.Time) *window {
	sec := at.Unix()
	if w := t.win.Load(); w != nil && w.contains(sec) {
		return w
	}
	w := windowAt(at, t.loc)
	if now := time.Now().Unix(); w.contains(now) {
		t.win.Store(w)
	}
	return w
}
