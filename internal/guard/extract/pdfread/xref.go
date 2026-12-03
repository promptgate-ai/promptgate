// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"bytes"
	"strconv"
)

// readXref reads the cross-reference sections from startxref back
// through Prev, newest first: a later section's entry wins.
func (d *doc) readXref() error {
	tail := d.b[max(0, len(d.b)-2048):]
	i := bytes.LastIndex(tail, []byte("startxref"))
	if i < 0 {
		return ErrSyntax
	}
	l := &lexer{b: tail, pos: i + len("startxref")}
	o, err := l.next()
	off, ok := integer(o)
	if err != nil || !ok {
		return ErrSyntax
	}
	seen := map[int64]bool{}
	for off > 0 && !seen[off] && len(seen) < 64 {
		seen[off] = true
		trailer, err := d.section(off)
		if err != nil {
			return err
		}
		if d.trailer == nil {
			d.trailer = trailer
		}
		// A hybrid file's xref stream holds what its table leaves out.
		if x, ok := integer(trailer["XRefStm"]); ok && !seen[x] {
			seen[x] = true
			_, _ = d.section(x)
		}
		off, _ = integer(trailer["Prev"])
	}
	return nil
}

// section reads one cross-reference table or stream at off and
// returns its trailer dictionary.
func (d *doc) section(off int64) (Dict, error) {
	if off < 0 || off >= int64(len(d.b)) {
		return nil, ErrSyntax
	}
	l := &lexer{b: d.b, pos: int(off)}
	l.skipSpace()
	if bytes.HasPrefix(d.b[l.pos:], []byte("xref")) {
		l.pos += 4
		return d.table(l)
	}
	s, ok := d.at(off).(*Stream)
	if !ok || s.Dict["Type"] != Name("XRef") {
		return nil, ErrSyntax
	}
	return s.Dict, d.xrefStream(s)
}

// table reads a classic table: subsections "first count" and 20-byte
// entries, then "trailer <<…>>".
func (d *doc) table(l *lexer) (Dict, error) {
	for {
		o, err := l.next()
		if err != nil {
			return nil, err
		}
		if k, ok := o.(keyword); ok && k == "trailer" {
			t, err := l.next()
			dict, ok := t.(Dict)
			if err != nil || !ok {
				return nil, ErrSyntax
			}
			return dict, nil
		}
		first, ok1 := integer(o)
		c, err := l.next()
		count, ok2 := integer(c)
		if err != nil || !ok1 || !ok2 || count < 0 || count > 1<<24 {
			return nil, ErrSyntax
		}
		for i := range count {
			l.skipSpace()
			offStr, genStr := l.word(), ""
			l.skipSpace()
			genStr = l.word()
			l.skipSpace()
			kind := l.word()
			off, e1 := strconv.ParseInt(offStr, 10, 64)
			_, e2 := strconv.ParseInt(genStr, 10, 64)
			if e1 != nil || e2 != nil {
				return nil, ErrSyntax
			}
			n := first + i
			if _, known := d.xref[n]; !known && kind == "n" && off > 0 {
				d.xref[n] = entry{offset: off}
			}
		}
	}
}

// xrefStream reads a cross-reference stream (PDF 1.5): fields of W
// bytes per entry, over the ranges of Index.
func (d *doc) xrefStream(s *Stream) error {
	data, err := d.decode(s)
	if err != nil {
		return err
	}
	wa, _ := s.Dict["W"].(Array)
	if len(wa) != 3 {
		return ErrSyntax
	}
	var w [3]int
	for i, v := range wa {
		n, ok := integer(v)
		if !ok || n < 0 || n > 8 {
			return ErrSyntax
		}
		w[i] = int(n)
	}
	size, _ := integer(s.Dict["Size"])
	index := []int64{0, size}
	if ia, ok := s.Dict["Index"].(Array); ok && len(ia)%2 == 0 {
		index = index[:0]
		for _, v := range ia {
			n, _ := integer(v)
			index = append(index, n)
		}
	}
	row := w[0] + w[1] + w[2]
	if row == 0 {
		return ErrSyntax
	}
	pos := 0
	for k := 0; k+1 < len(index); k += 2 {
		for i := range index[k+1] {
			if pos+row > len(data) {
				return nil
			}
			typ := int64(1)
			if w[0] > 0 {
				typ = field(data[pos : pos+w[0]])
			}
			f2 := field(data[pos+w[0] : pos+w[0]+w[1]])
			f3 := field(data[pos+w[0]+w[1] : pos+row])
			pos += row
			n := index[k] + i
			if _, known := d.xref[n]; known {
				continue
			}
			switch typ {
			case 1:
				d.xref[n] = entry{offset: f2}
			case 2:
				d.xref[n] = entry{stm: f2, idx: f3, inStream: true}
			}
		}
	}
	return nil
}

func field(b []byte) int64 {
	var v int64
	for _, c := range b {
		v = v<<8 | int64(c)
	}
	return v
}

// repair rebuilds the cross-reference data by finding every "n g obj"
// in the file, the last of a number winning, and takes the trailer
// with a Root — or the catalog — as the trailer.
func (d *doc) repair() error {
	d.xref, d.cache, d.trailer = map[int64]entry{}, map[int64]Object{}, nil
	b := d.b
	for i := 0; i+3 <= len(b); {
		j := bytes.Index(b[i:], []byte("obj"))
		if j < 0 {
			break
		}
		at := i + j
		i = at + 3
		if n, start, ok := objHeader(b, at); ok {
			d.xref[n] = entry{offset: int64(start)}
		}
	}
	for i := 0; ; {
		j := bytes.Index(b[i:], []byte("trailer"))
		if j < 0 {
			break
		}
		l := &lexer{b: b, pos: i + j + len("trailer")}
		if t, err := l.next(); err == nil {
			if dict, ok := t.(Dict); ok && dict["Root"] != nil {
				d.trailer = dict
			}
		}
		i += j + len("trailer")
	}
	if d.trailer == nil {
		for n := range d.xref {
			if c := d.dict(Ref{Num: n}); c != nil && c["Type"] == Name("Catalog") {
				d.trailer = Dict{"Root": Ref{Num: n}}
				break
			}
		}
	}
	if d.trailer == nil {
		return ErrSyntax
	}
	return nil
}

// objHeader reads back from the "obj" at i: "<num> <gen> obj", and
// returns the number and where it starts.
func objHeader(b []byte, i int) (int64, int, bool) {
	if i+3 < len(b) && !isSpace(b[i+3]) && !isDelim(b[i+3]) {
		return 0, 0, false // "objects", "endobj" are checked below
	}
	j := i
	for j > 0 && isSpace(b[j-1]) {
		j--
	}
	genEnd := j
	for j > 0 && b[j-1] >= '0' && b[j-1] <= '9' {
		j--
	}
	if j == genEnd {
		return 0, 0, false
	}
	for j > 0 && isSpace(b[j-1]) {
		j--
	}
	numEnd := j
	for j > 0 && b[j-1] >= '0' && b[j-1] <= '9' {
		j--
	}
	if j == numEnd || (j > 0 && !isSpace(b[j-1]) && !isDelim(b[j-1])) {
		return 0, 0, false
	}
	n, err := strconv.ParseInt(string(b[j:numEnd]), 10, 64)
	return n, j, err == nil
}
