// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"bytes"
	"context"
)

// entry says where an object is: at an offset in the file, or the
// index-th object in object stream stm.
type entry struct {
	offset   int64
	stm, idx int64
	inStream bool
}

// doc is an opened file.
type doc struct {
	b       []byte
	xref    map[int64]entry
	trailer Dict
	cache   map[int64]Object
	stms    map[int64][]Object // decoded object streams
	loading map[int64]bool     // reference cycles
	w       *work
	// fontCache holds fonts by object number, read once per file.
	fontCache map[int64]*font
}

// open reads the cross-reference data, or rebuilds it by scanning the
// file when it is missing or broken.
func open(ctx context.Context, b []byte, lim Limits) (*doc, error) {
	head := b[:min(len(b), 1024)]
	if !bytes.Contains(head, []byte("%PDF-")) {
		return nil, ErrNotPDF
	}
	d := &doc{b: b, xref: map[int64]entry{}, cache: map[int64]Object{}, stms: map[int64][]Object{},
		loading: map[int64]bool{}, w: newWork(ctx, lim)}
	if err := d.readXref(); err != nil || d.catalog() == nil {
		if err := d.repair(); err != nil {
			return nil, err
		}
	}
	if _, ok := d.trailer["Encrypt"]; ok {
		return nil, ErrEncrypted
	}
	if d.catalog() == nil {
		return nil, ErrSyntax
	}
	return d, nil
}

// catalog is the document's root dictionary.
func (d *doc) catalog() Dict {
	c, _ := d.resolve(d.trailer["Root"]).(Dict)
	return c
}

// resolve follows references to the object they point to.
func (d *doc) resolve(o Object) Object {
	for range 8 {
		r, ok := o.(Ref)
		if !ok {
			return o
		}
		o = d.object(r.Num)
	}
	return nil
}

// dict resolves o as a dictionary; a stream's dictionary counts too.
func (d *doc) dict(o Object) Dict {
	switch v := d.resolve(o).(type) {
	case Dict:
		return v
	case *Stream:
		return v.Dict
	}
	return nil
}

// object loads indirect object n, nil when it can't.
func (d *doc) object(n int64) Object {
	if o, ok := d.cache[n]; ok {
		return o
	}
	if d.loading[n] || !d.w.step() {
		return nil
	}
	d.loading[n] = true
	defer delete(d.loading, n)
	e, ok := d.xref[n]
	var o Object
	switch {
	case !ok:
	case e.inStream:
		o = d.fromStream(e.stm, e.idx)
	default:
		o = d.at(e.offset)
	}
	d.cache[n] = o
	return o
}

// at reads "n g obj <object>" at offset, with its stream data.
func (d *doc) at(offset int64) Object {
	if offset < 0 || offset >= int64(len(d.b)) {
		return nil
	}
	l := &lexer{b: d.b, pos: int(offset)}
	if _, err := l.next(); err != nil { // object number
		return nil
	}
	if _, err := l.next(); err != nil { // generation
		return nil
	}
	if k, err := l.next(); err != nil || k != keyword("obj") {
		return nil
	}
	o, err := l.next()
	if err != nil {
		return o
	}
	dict, ok := o.(Dict)
	if !ok {
		return o
	}
	save := l.pos
	if k, err := l.next(); err != nil || k != keyword("stream") {
		l.pos = save
		return dict
	}
	return &Stream{Dict: dict, Raw: d.streamData(l.pos, dict)}
}

// streamData is the data after "stream": Length bytes when they end at
// endstream, else up to endstream.
func (d *doc) streamData(pos int, dict Dict) []byte {
	if pos < len(d.b) && d.b[pos] == '\r' {
		pos++
	}
	if pos < len(d.b) && d.b[pos] == '\n' {
		pos++
	}
	if n, ok := integer(d.resolve(dict["Length"])); ok && n >= 0 && int64(pos)+n <= int64(len(d.b)) {
		end := pos + int(n)
		rest := d.b[end:min(len(d.b), end+32)]
		if bytes.Contains(rest, []byte("endstream")) {
			return d.b[pos:end]
		}
	}
	i := bytes.Index(d.b[pos:], []byte("endstream"))
	if i < 0 {
		return d.b[pos:]
	}
	return bytes.TrimRight(d.b[pos:pos+i], "\r\n")
}

// fromStream reads the idx-th object of object stream stm.
func (d *doc) fromStream(stm, idx int64) Object {
	objs, ok := d.stms[stm]
	if !ok {
		objs = d.parseObjStream(stm)
		d.stms[stm] = objs
	}
	if idx < 0 || idx >= int64(len(objs)) {
		return nil
	}
	return objs[idx]
}

func (d *doc) parseObjStream(stm int64) []Object {
	s, ok := d.object(stm).(*Stream)
	if !ok {
		return nil
	}
	data, err := d.decode(s)
	if err != nil {
		return nil
	}
	n, _ := integer(d.resolve(s.Dict["N"]))
	first, _ := integer(d.resolve(s.Dict["First"]))
	if n <= 0 || n > 1<<20 || first < 0 || first > int64(len(data)) {
		return nil
	}
	l := &lexer{b: data}
	offsets := make([]int64, 0, n)
	for range n {
		if _, err := l.next(); err != nil {
			break
		}
		o, err := l.next()
		off, ok := integer(o)
		if err != nil || !ok {
			break
		}
		offsets = append(offsets, off)
	}
	objs := make([]Object, len(offsets))
	for i, off := range offsets {
		if first+off >= int64(len(data)) {
			continue
		}
		ol := &lexer{b: data, pos: int(first + off)}
		objs[i], _ = ol.next()
	}
	return objs
}
