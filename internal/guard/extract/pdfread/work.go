// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"context"
	"time"
)

// Limits bound the work one file may cause.
type Limits struct {
	Stream   int // bytes one stream may inflate to
	Total    int // bytes all streams of a file may inflate to
	Objects  int // indirect objects and content operators read
	MaxPages int
	MaxText  int // bytes of text returned
}

// DefaultLimits suit attachments: an ordinary file uses a fraction.
var DefaultLimits = Limits{Stream: 16 << 20, Total: 64 << 20, Objects: 2_000_000, MaxPages: 2000, MaxText: 4 << 20}

// work counts what a file has cost and stops it at the limits or the
// context's end. It is checked inside every loop that a crafted file
// could make long, so a deadline stops the reader within milliseconds.
type work struct {
	ctx     context.Context
	lim     Limits
	total   int
	steps   int
	stopped bool
	next    time.Time
}

func newWork(ctx context.Context, lim Limits) *work {
	return &work{ctx: ctx, lim: lim}
}

// step counts one unit of work; false means stop.
func (w *work) step() bool {
	if w.stopped {
		return false
	}
	w.steps++
	if w.steps > w.lim.Objects {
		w.stopped = true
		return false
	}
	if w.steps&1023 == 0 && w.ctx.Err() != nil {
		w.stopped = true
	}
	return !w.stopped
}

// inflated charges n more decompressed bytes to a stream now holding
// have; false means over a limit, or stop.
func (w *work) inflated(n, have int) bool {
	w.total += n
	if have+n > w.lim.Stream || w.total > w.lim.Total || w.ctx.Err() != nil {
		w.stopped = true
	}
	return !w.stopped
}

// err is why work stopped.
func (w *work) err() error {
	if !w.stopped {
		return nil
	}
	if w.ctx.Err() != nil {
		return w.ctx.Err()
	}
	return ErrLimit
}
