// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"testing"
)

// file builds a PDF: objects 1… in order (object 1 is the catalog),
// a classic xref table and a trailer, plus extra trailer entries.
func file(objs []string, trailer string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d /Root 1 0 R %s>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailer, x)
	return b.Bytes()
}

// stream is a stream object holding data, Flate-compressed when z.
func stream(dict string, data string, z bool) string {
	if z {
		var c bytes.Buffer
		w := zlib.NewWriter(&c)
		w.Write([]byte(data))
		w.Close()
		data, dict = c.String(), dict+" /Filter /FlateDecode"
	}
	return fmt.Sprintf("<<%s /Length %d>>\nstream\n%s\nendstream", dict, len(data), data)
}

// onePage is a catalog, a page tree with one page, the given content
// and font F1 (fontObj; "" is Helvetica with WinAnsi).
func onePage(content, fontObj string, more ...string) []byte {
	if fontObj == "" {
		fontObj = "<</Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding>>"
	}
	objs := []string{
		"<</Type /Catalog /Pages 2 0 R>>",
		"<</Type /Pages /Kids [3 0 R] /Count 1>>",
		"<</Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources <</Font <</F1 5 0 R>> /XObject <</X1 6 0 R>>>>>>",
		stream("", content, true),
		fontObj,
	}
	return file(append(objs, more...), "")
}

func text(t *testing.T, pdf []byte) string {
	t.Helper()
	s, err := Text(context.Background(), pdf, DefaultLimits)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	return s
}
