// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package extract

import (
	"context"
	"errors"
	"runtime"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/guard/extract/pdfread"
)

// ErrTimeout means extraction took longer than Limits.Timeout.
var ErrTimeout = errors.New("attachment took too long to read")

// pdfSlots bounds concurrent PDF extractions, so crafted files that
// keep the reader busy can't pile up beyond the CPUs.
var pdfSlots = make(chan struct{}, runtime.GOMAXPROCS(0))

// pdf extracts the text layer of every page within the limits. Scanned
// PDFs have none and encrypted ones can't be read: both are
// ErrUnreadable, as is a file that hits a limit (a stream that inflates
// past MaxUnpacked). The reader checks the deadline inside its loops,
// so a slot is free again within milliseconds of it; a panic counts as
// unreadable rather than taking the gateway down.
func (l Limits) pdf(b []byte) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), l.Timeout)
	defer cancel()
	select {
	case pdfSlots <- struct{}{}:
	case <-ctx.Done():
		return "", ErrTimeout
	}
	defer func() { <-pdfSlots }()
	return l.pdfText(ctx, b)
}

func (l Limits) pdfText(ctx context.Context, b []byte) (text string, err error) {
	defer func() {
		if recover() != nil {
			text, err = "", ErrUnreadable
		}
	}()
	lim := pdfread.DefaultLimits
	lim.MaxPages, lim.MaxText = l.MaxPages, l.MaxText
	lim.Total, lim.Stream = int(l.MaxUnpacked), min(lim.Stream, int(l.MaxUnpacked))
	s, err := pdfread.Text(ctx, b, lim)
	switch {
	case ctx.Err() != nil:
		return "", ErrTimeout
	case err != nil:
		return "", ErrUnreadable
	case strings.TrimSpace(s) == "":
		return "", ErrUnreadable // scanned: the pages are images
	}
	return s, nil
}
