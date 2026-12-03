// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"context"
	"testing"
	"time"
)

// FuzzText feeds the reader broken and hostile files: it must not
// panic, and must stay within its limits and a deadline.
func FuzzText(f *testing.F) {
	f.Add(onePage("BT /F1 12 Tf 72 700 Td (seed) Tj ET", "", "<<>>"))
	f.Add(onePage("BT /F1 12 Tf [(a) -500 (b)] TJ ET", "<</Type /Font /Subtype /Type0 /Encoding /Identity-H /ToUnicode 6 0 R>>",
		stream("", "1 beginbfrange <00> <FF> <0041> endbfrange", false)))
	f.Add([]byte("%PDF-1.4\n1 0 obj <</Type /Catalog /Pages 1 0 R>> endobj trailer <</Root 1 0 R>>"))
	f.Add([]byte("%PDF-"))
	lim := Limits{Stream: 1 << 20, Total: 4 << 20, Objects: 100_000, MaxPages: 20, MaxText: 1 << 16}
	f.Fuzz(func(t *testing.T, b []byte) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		start := time.Now()
		s, _ := Text(ctx, b, lim)
		if len(s) > lim.MaxText {
			t.Errorf("%d bytes of text", len(s))
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("took %v", d)
		}
	})
}
