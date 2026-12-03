// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"bytes"
	"compress/flate"
	"compress/lzw"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// An xref stream (PNG Up predictor) pointing into an object stream.
func TestXrefStreamAndObjectStream(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	offs := map[int]int{}
	obj := func(n int, s string) { offs[n] = b.Len(); fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, s) }
	obj(1, "<</Type /Catalog /Pages 2 0 R>>")
	obj(2, "<</Type /Pages /Kids [3 0 R] /Count 1>>")
	obj(3, "<</Type /Page /Parent 2 0 R /Contents 4 0 R /Resources <</Font <</F1 5 0 R>>>>>>")
	obj(4, stream("", "BT /F1 12 Tf 72 700 Td (from an object stream) Tj ET", true))
	inner := "5 0 <</Type /Font /Subtype /Type1 /BaseFont /Helvetica>>"
	obj(6, stream("/Type /ObjStm /N 1 /First 4", inner, true))
	xoff := b.Len()
	rows := [][]byte{}
	for n := range 8 {
		switch {
		case n == 0:
			rows = append(rows, []byte{0, 0, 0, 0, 0, 0xff, 0xff})
		case n == 5:
			rows = append(rows, []byte{2, 0, 0, 0, 6, 0, 0})
		case n == 7:
			rows = append(rows, []byte{1, 0, 0, byte(xoff >> 8), byte(xoff), 0, 0})
		default:
			o := offs[n]
			rows = append(rows, []byte{1, 0, 0, byte(o >> 8), byte(o), 0, 0})
		}
	}
	var pred []byte
	prev := make([]byte, 7)
	for _, r := range rows { // PNG Up: each byte minus the one above
		pred = append(pred, 2)
		for i := range r {
			pred = append(pred, r[i]-prev[i])
		}
		prev = r
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(pred)
	w.Close()
	fmt.Fprintf(&b, "7 0 obj\n<</Type /XRef /Size 8 /W [1 4 2] /Root 1 0 R /Filter /FlateDecode /DecodeParms <</Predictor 12 /Columns 7>> /Length %d>>\nstream\n", z.Len())
	b.Write(z.Bytes())
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xoff)
	if got := text(t, b.Bytes()); got != "from an object stream" {
		t.Errorf("%q", got)
	}
}

func TestRepairAndUpdates(t *testing.T) {
	good := onePage("BT /F1 12 Tf 72 700 Td (repaired) Tj ET", "", "<<>>")
	broken := bytes.Replace(good, []byte("startxref\n"), []byte("startxref\n9"), 1) // offset now wrong
	if got := text(t, broken); got != "repaired" {
		t.Errorf("broken xref: %q", got)
	}
	noTable := good[:bytes.Index(good, []byte("xref\n0"))]
	if got := text(t, append(noTable, "trailer <</Root 1 0 R>>\n%%EOF"...)); got != "repaired" {
		t.Errorf("no xref table: %q", got)
	}
	// An incremental update replaces the content stream.
	upd := append([]byte(nil), good...)
	prev := bytes.LastIndex(good, []byte("startxref\n"))
	var prevOff int
	fmt.Sscanf(string(good[prev+10:]), "%d", &prevOff)
	off := len(upd)
	upd = append(upd, "4 0 obj\n"+stream("", "BT /F1 12 Tf 72 700 Td (updated) Tj ET", false)+"\nendobj\n"...)
	x := len(upd)
	upd = append(upd, fmt.Sprintf("xref\n4 1\n%010d 00000 n \ntrailer\n<</Size 7 /Root 1 0 R /Prev %d>>\nstartxref\n%d\n%%%%EOF\n", off, prevOff, x)...)
	if got := text(t, upd); got != "updated" {
		t.Errorf("incremental update: %q", got)
	}
}

func TestFilters(t *testing.T) {
	var raw bytes.Buffer
	fw, _ := flate.NewWriter(&raw, flate.BestSpeed)
	fw.Write([]byte("BT (raw deflate) Tj ET"))
	fw.Close()
	a85 := make([]byte, ascii85.MaxEncodedLen(len("BT (ascii85) Tj ET")))
	a85 = a85[:ascii85.Encode(a85, []byte("BT (ascii85) Tj ET"))]
	for want, s := range map[string]string{
		"raw deflate": fmt.Sprintf("<</Filter /FlateDecode /Length %d>>\nstream\n%s\nendstream", raw.Len(), raw.String()),
		"hex":         "<</Filter /ASCIIHexDecode>>\nstream\n4254202868657829 20546a204554>\nendstream",
		"ascii85":     "<</Filter [/ASCII85Decode]>>\nstream\n<~" + string(a85) + "~>\nendstream",
		"run":         "<</Filter /RunLengthDecode>>\nstream\n\x0dBT (run) Tj ET\x80\nendstream",
	} {
		pdf := file([]string{"<</Type /Catalog /Pages 2 0 R>>", "<</Type /Pages /Kids [3 0 R] /Count 1>>",
			"<</Type /Page /Parent 2 0 R /Contents 4 0 R>>", s}, "")
		if got := text(t, pdf); got != want {
			t.Errorf("%s: %q", want, got)
		}
	}
	var z bytes.Buffer
	lw := lzw.NewWriter(&z, lzw.MSB, 8)
	lw.Write([]byte("BT (lzw) Tj ET"))
	lw.Close()
	pdf := file([]string{"<</Type /Catalog /Pages 2 0 R>>", "<</Type /Pages /Kids [3 0 R] /Count 1>>", "<</Type /Page /Parent 2 0 R /Contents 4 0 R>>",
		fmt.Sprintf("<</Filter /LZWDecode /DecodeParms <</EarlyChange 0>> /Length %d>>\nstream\n%s\nendstream", z.Len(), z.String())}, "")
	if got := text(t, pdf); got != "lzw" {
		t.Errorf("lzw: %q", got)
	}
}

func TestRefusals(t *testing.T) {
	ctx := context.Background()
	if _, err := Text(ctx, []byte("PK\x03\x04 not a pdf"), DefaultLimits); !errors.Is(err, ErrNotPDF) {
		t.Errorf("not a PDF: %v", err)
	}
	enc := file([]string{"<</Type /Catalog /Pages 2 0 R>>", "<</Type /Pages /Kids [] /Count 0>>",
		"<</Filter /Standard /V 1>>"}, "/Encrypt 3 0 R")
	if _, err := Text(ctx, enc, DefaultLimits); !errors.Is(err, ErrEncrypted) {
		t.Errorf("encrypted: %v", err)
	}
	// A stream that inflates past the limit stops at it, at once.
	var z bytes.Buffer
	w, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	chunk := bytes.Repeat([]byte("(A) Tj "), 1<<14)
	for range (40 << 20) / len(chunk) {
		w.Write(chunk)
	}
	w.Close()
	bomb := onePage("", "", "<<>>")
	bomb = bytes.Replace(bomb, []byte("/Contents 4 0 R"), []byte("/Contents 7 0 R"), 1)
	bomb = append(bomb, fmt.Sprintf("7 0 obj\n<</Filter /FlateDecode /Length %d>>\nstream\n", z.Len())...)
	bomb = append(append(bomb, z.Bytes()...), "\nendstream\nendobj\n"...)
	start := time.Now()
	_, err := Text(ctx, bomb, Limits{Stream: 16 << 20, Total: 64 << 20, Objects: 1 << 20, MaxPages: 10, MaxText: 1 << 20})
	if !errors.Is(err, ErrLimit) && err != nil {
		t.Errorf("bomb: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("bomb took %v", d)
	}
	// A deadline stops the reader inside its loops.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	long := onePage(strings.Repeat("BT /F1 12 Tf (x) Tj ET\n", 200000), "", "<<>>")
	if _, err := Text(cctx, long, DefaultLimits); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	// So does the work limit.
	if _, err := Text(ctx, long, Limits{Stream: 64 << 20, Total: 64 << 20, Objects: 1000, MaxPages: 10, MaxText: 1 << 20}); !errors.Is(err, ErrLimit) {
		t.Errorf("work limit: %v", err)
	}
}

func TestLexer(t *testing.T) {
	l := &lexer{b: []byte(`<</A#20B 1 /C [2.5 -3 (s(n)\)) <4142> true null] /D 4 0 R /E <<>> >>`)}
	o, err := l.next()
	d, ok := o.(Dict)
	if err != nil || !ok {
		t.Fatalf("%v %v", o, err)
	}
	arr, _ := d["C"].(Array)
	if d["A B"] != int64(1) || d["D"] != (Ref{4, 0}) || len(arr) != 6 || string(arr[2].(String)) != "s(n))" ||
		string(arr[3].(String)) != "AB" || arr[4] != true || arr[5] != nil || arr[0] != 2.5 {
		t.Errorf("%#v", d)
	}
	deep := strings.Repeat("[", 200) + strings.Repeat("]", 200)
	if _, err := (&lexer{b: []byte(deep)}).next(); !errors.Is(err, ErrLimit) {
		t.Errorf("deep nesting: %v", err)
	}
}
