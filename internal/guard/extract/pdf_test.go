// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package extract

import (
	"errors"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/guard/extract/extracttest"
)

// The timeouts are tested without racing the clock: Windows timers tick
// in milliseconds, and a tiny PDF parses within one tick.
func TestPDFTimeout(t *testing.T) {
	l := Limits{MaxText: 1 << 20, MaxUnpacked: 1 << 20, MaxPages: 100, Timeout: 20 * time.Millisecond}
	// A deadline already passed stops before the next page.
	if _, err := l.pdfPages(extracttest.MakePDF("x"), time.Now().Add(-time.Second)); !errors.Is(err, ErrTimeout) {
		t.Errorf("page deadline: %v", err)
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
