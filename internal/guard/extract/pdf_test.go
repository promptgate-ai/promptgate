// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package extract

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/guard/extract/extracttest"
)

// The timeouts are tested without racing the clock: Windows timers tick
// in milliseconds, and a tiny PDF parses within one tick.
func TestPDFTimeout(t *testing.T) {
	l := Limits{MaxText: 1 << 20, MaxUnpacked: 1 << 20, MaxPages: 100, Timeout: 20 * time.Millisecond}
	// A deadline already passed stops the reader.
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := l.pdfText(ctx, extracttest.MakePDF("x")); !errors.Is(err, ErrTimeout) {
		t.Errorf("deadline: %v", err)
	}
	// With every parser slot taken, a request gives up after Timeout.
	for range cap(pdfSlots) {
		pdfSlots <- struct{}{}
	}
	_, _, err := l.Text(extracttest.MakePDF("x"))
	for range cap(pdfSlots) {
		<-pdfSlots
	}
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("no free slot: %v", err)
	}
}
