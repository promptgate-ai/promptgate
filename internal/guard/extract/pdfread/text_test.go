// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	widths := "/FirstChar 32 /LastChar 122 /Widths [" + strings.Repeat("500 ", 91) + "]"
	helv := "<</Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding " + widths + ">>"
	for name, c := range map[string]struct {
		content, font, want string
		more                []string
	}{
		"lines and words": {content: "BT /F1 12 Tf 14 TL 72 700 Td (Hello) Tj (world) ' 0 -14 Td (third line) Tj ET",
			want: "Hello\nworld\nthird line"},
		"TJ kerning keeps words, gaps split them": {
			content: "BT /F1 10 Tf 72 700 Td [(Ker) -20 (ning) -600 (gap)] TJ ET", font: helv, want: "Kerning gap"},
		"pieces of a word placed apart": {
			// "calcula" is 7 glyphs of 5 units at size 10: the next piece starts right after.
			content: "BT /F1 10 Tf 1 0 0 1 72 700 Tm (calcula) Tj 1 0 0 1 107 700 Tm (tions) Tj 1 0 0 1 150 700 Tm (next) Tj ET",
			font:    helv, want: "calculations next"},
		"escapes, octal, hex": {content: `BT /F1 12 Tf 72 700 Td (a\(b\)c \344\366 \\ end) Tj 0 -14 Td <48 69 21> Tj ET`,
			want: "a(b)c äö \\ end\nHi!"},
		"Differences": {content: "BT /F1 12 Tf 72 700 Td (\x01\x02\x03) Tj ET",
			font: "<</Type /Font /Subtype /Type1 /BaseFont /X /Encoding <</Type /Encoding /Differences [1 /H /adieresis /uni20AC]>>>>",
			want: "Hä€"},
		"ToUnicode over a simple font, Word's two-byte codespace": {
			content: "BT /F1 12 Tf 72 700 Td (AB\x80) Tj ET",
			font:    "<</Type /Font /Subtype /TrueType /BaseFont /X /Encoding /WinAnsiEncoding /ToUnicode 7 0 R>>",
			more:    []string{"<</Type /XObject /Subtype /Form /BBox [0 0 1 1]>>", stream("", "1 begincodespacerange <0000> <FFFF> endcodespacerange 1 beginbfchar <41> <0058> endbfchar", false)},
			want:    "XB€"},
		"Type0 Identity-H with bfrange": {
			content: "BT /F1 12 Tf 72 700 Td <000100020003> Tj ET",
			font:    "<</Type /Font /Subtype /Type0 /BaseFont /X /Encoding /Identity-H /ToUnicode 7 0 R>>",
			more: []string{"<</Type /XObject /Subtype /Form /BBox [0 0 1 1]>>", stream("",
				"1 begincodespacerange <0000> <FFFF> endcodespacerange 2 beginbfrange <0001> <0002> <00C4> <0003> <0003> [<D83DDE00>] endbfrange", false)},
			want: "ÄÅ😀"},
		"Type0 without ToUnicode reads nothing": {
			content: "BT /F1 12 Tf 72 700 Td <00010002> Tj ET",
			font:    "<</Type /Font /Subtype /Type0 /BaseFont /X /Encoding /Identity-H>>", want: ""},
		"form XObject": {content: "BT /F1 12 Tf 72 700 Td (page) Tj ET /X1 Do",
			more: []string{stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", "BT /F1 12 Tf 72 600 Td (in a form) Tj ET", true)},
			want: "page\nin a form"},
		"inline image skipped": {content: "BT /F1 12 Tf 72 700 Td (before) Tj ET BI /W 2 /H 2 /BPC 8 /CS /G ID \x00) ( BT (no) Tj\n EI BT /F1 12 Tf 72 680 Td (after) Tj ET",
			want: "before\nafter"},
		"hidden text is text": {content: "1 1 1 rg BT /F1 1 Tf 3 Tr 2000 2000 Td (white tiny invisible offpage) Tj ET",
			want: "white tiny invisible offpage"},
	} {
		more := c.more
		if more == nil {
			more = []string{"<</Type /XObject /Subtype /Form /BBox [0 0 1 1]>>"}
		}
		got := text(t, onePage(c.content, c.font, more...))
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestPagesInOrder(t *testing.T) {
	objs := []string{
		"<</Type /Catalog /Pages 2 0 R>>",
		"<</Type /Pages /Kids [3 0 R 4 0 R] /Count 3 /Resources <</Font <</F1 7 0 R>>>>>>",
		"<</Type /Page /Parent 2 0 R /Contents 5 0 R>>",
		"<</Type /Pages /Parent 2 0 R /Kids [6 0 R 2 0 R] /Count 2>>", // a cycle back to the root
		stream("", "BT /F1 12 Tf (one) Tj ET", false),
		"<</Type /Page /Parent 4 0 R /Contents [8 0 R 9 0 R]>>",
		"<</Type /Font /Subtype /Type1 /BaseFont /Helvetica>>",
		stream("", "BT /F1 12 Tf 14 TL (two) Tj", false),
		stream("", "(still two) ' ET", false),
	}
	if got := text(t, file(objs, "")); got != "one\n\ntwo\nstill two" {
		t.Errorf("%q", got)
	}
}
