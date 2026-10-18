// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"sort"
	"strings"
)

// officeFormat tells docx, xlsx and pptx apart by their main part.
func officeFormat(b []byte) Format {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return Unknown
	}
	for _, f := range z.File {
		switch {
		case f.Name == "word/document.xml":
			return DOCX
		case f.Name == "xl/workbook.xml":
			return XLSX
		case f.Name == "ppt/presentation.xml":
			return PPTX
		}
	}
	return Unknown
}

// textParts are the XML parts holding a document's text, and the
// elements whose character data is text.
var textParts = map[Format]struct {
	match func(name string) bool
	elems map[string]bool
}{
	DOCX: {func(n string) bool {
		return n == "word/document.xml" || strings.HasPrefix(n, "word/header") || strings.HasPrefix(n, "word/footer") ||
			n == "word/footnotes.xml" || n == "word/endnotes.xml" || n == "word/comments.xml"
	}, map[string]bool{"t": true}},
	XLSX: {func(n string) bool {
		return n == "xl/sharedStrings.xml" || strings.HasPrefix(n, "xl/worksheets/sheet") || strings.HasPrefix(n, "xl/comments")
	}, map[string]bool{"t": true, "v": true}},
	PPTX: {func(n string) bool {
		return strings.HasPrefix(n, "ppt/slides/slide") || strings.HasPrefix(n, "ppt/notesSlides/notesSlide")
	}, map[string]bool{"t": true}},
}

// ErrTooBig means an attachment unpacks to more than the limit.
var ErrTooBig = errors.New("attachment unpacks to more than the limit")

// office reads the text elements of an OOXML document in part order.
func (l Limits) office(b []byte, f Format) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return "", ErrUnreadable
	}
	spec := textParts[f]
	var parts []*zip.File
	for _, zf := range z.File {
		if path.Ext(zf.Name) == ".xml" && spec.match(zf.Name) {
			parts = append(parts, zf)
		}
	}
	sort.Slice(parts, func(i, j int) bool { return naturalLess(parts[i].Name, parts[j].Name) })
	var out strings.Builder
	budget := l.MaxUnpacked
	for _, zf := range parts {
		rc, err := zf.Open()
		if err != nil {
			return "", ErrUnreadable
		}
		// The limit counts real bytes, not the sizes the archive claims.
		lr := &io.LimitedReader{R: rc, N: budget + 1}
		err = xmlText(lr, spec.elems, &out, l.MaxText)
		rc.Close()
		budget = lr.N - 1
		if budget < 0 {
			return "", ErrTooBig
		}
		if err != nil {
			return "", ErrUnreadable
		}
		if out.Len() >= l.MaxText {
			break
		}
	}
	return out.String(), nil
}

// xmlText appends the character data of the given local element names,
// one element per line.
func xmlText(r io.Reader, elems map[string]bool, out *strings.Builder, max int) error {
	dec := xml.NewDecoder(r)
	in := 0
	for out.Len() < max {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if elems[t.Name.Local] {
				in++
			}
		case xml.EndElement:
			if elems[t.Name.Local] && in > 0 {
				in--
				out.WriteByte('\n')
			}
		case xml.CharData:
			if in > 0 {
				out.Write(t)
			}
		}
	}
	return nil
}

// naturalLess orders slide2 before slide10.
func naturalLess(a, b string) bool {
	na, nb := trailingNum(a), trailingNum(b)
	if pa, pb := strings.TrimRight(strings.TrimSuffix(a, ".xml"), "0123456789"),
		strings.TrimRight(strings.TrimSuffix(b, ".xml"), "0123456789"); pa != pb || na == nb {
		return a < b
	}
	return na < nb
}

func trailingNum(s string) int {
	s = strings.TrimSuffix(s, ".xml")
	n, mul := 0, 1
	for i := len(s) - 1; i >= 0 && s[i] >= '0' && s[i] <= '9'; i-- {
		n += int(s[i]-'0') * mul
		mul *= 10
	}
	return n
}
