// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package extract_test

import (
	"strings"
	"testing"

	. "github.com/promptgate-ai/promptgate/internal/guard/extract"
	"github.com/promptgate-ai/promptgate/internal/guard/extract/extracttest"
)

func benchText(b *testing.B, doc []byte) {
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := DefaultLimits.Text(doc); err != nil {
			b.Fatal(err)
		}
	}
}

func pages(n int) []string {
	p := make([]string, n)
	for i := range p {
		p[i] = strings.Repeat("Quarterly numbers for the project. ", 40)
	}
	return p
}

func BenchmarkPDF10Pages(b *testing.B) { benchText(b, extracttest.MakePDF(pages(10)...)) }
func BenchmarkDOCX10Pages(b *testing.B) {
	benchText(b, extracttest.MakeDOCX(pages(10)...))
}
