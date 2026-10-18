// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package extract

import (
	"bytes"
	"errors"
	"runtime"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
)

// ErrTimeout means extraction took longer than Limits.Timeout.
var ErrTimeout = errors.New("attachment took too long to read")

// pdfSlots bounds concurrent PDF extractions, so crafted files that
// keep a parser busy can't pile up beyond the CPUs.
var pdfSlots = make(chan struct{}, runtime.GOMAXPROCS(0))

// pdf extracts the text layer page by page within the limits. Scanned
// PDFs have none and encrypted ones can't be read: both are
// ErrUnreadable. The parser is third-party code fed untrusted input: it
// runs on its own goroutine under a deadline, and a panic is reported
// as unreadable rather than taking the gateway down.
func (l Limits) pdf(b []byte) (string, error) {
	select {
	case pdfSlots <- struct{}{}:
	case <-time.After(l.Timeout):
		return "", ErrTimeout
	}
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	deadline := time.Now().Add(l.Timeout)
	go func() {
		defer func() { <-pdfSlots }()
		defer func() {
			if recover() != nil {
				done <- result{"", ErrUnreadable}
			}
		}()
		s, err := l.pdfPages(b, deadline)
		done <- result{s, err}
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-time.After(time.Until(deadline)):
		return "", ErrTimeout // the goroutine stops at its next page
	}
}

func (l Limits) pdfPages(b []byte, deadline time.Time) (string, error) {
	r, err := pdf.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return "", ErrUnreadable
	}
	pages := r.NumPage()
	if pages > l.MaxPages {
		pages = l.MaxPages
	}
	var out strings.Builder
	fonts := map[string]*pdf.Font{}
	for i := 1; i <= pages && out.Len() < l.MaxText; i++ {
		if time.Now().After(deadline) {
			return "", ErrTimeout
		}
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		for _, name := range p.Fonts() { // parse each font's charmap once
			if _, ok := fonts[name]; !ok {
				font := p.Font(name)
				fonts[name] = &font
			}
		}
		text, err := p.GetPlainText(fonts)
		if err != nil {
			return "", ErrUnreadable
		}
		out.WriteString(text)
		out.WriteByte('\n')
	}
	if strings.TrimSpace(out.String()) == "" {
		return "", ErrUnreadable // scanned: the pages are images
	}
	return out.String(), nil
}
