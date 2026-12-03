// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"context"
	"strings"
)

// page is a leaf of the page tree with the resources it inherits.
type page struct {
	dict      Dict
	resources Dict
}

// pages walks the page tree in order, at most max leaves.
func (d *doc) pages(max int) []page {
	var out []page
	seen := map[Ref]bool{}
	var walk func(o Object, res Dict, depth int)
	walk = func(o Object, res Dict, depth int) {
		if len(out) >= max || depth > 32 || !d.w.step() {
			return
		}
		if r, ok := o.(Ref); ok {
			if seen[r] {
				return
			}
			seen[r] = true
		}
		node := d.dict(o)
		if node == nil {
			return
		}
		if r := d.dict(node["Resources"]); r != nil {
			res = r
		}
		kids, isTree := d.resolve(node["Kids"]).(Array)
		if node["Type"] == Name("Pages") || isTree && node["Type"] != Name("Page") {
			for _, k := range kids {
				walk(k, res, depth+1)
			}
			return
		}
		out = append(out, page{dict: node, resources: res})
	}
	walk(d.catalog()["Pages"], nil, 0)
	return out
}

// Text reads the text of every page of a PDF, a line break between
// lines and a blank line between pages, within the limits. A file with
// no text layer (scanned) gives "" and no error; an encrypted one
// ErrEncrypted.
func Text(ctx context.Context, b []byte, lim Limits) (string, error) {
	d, err := open(ctx, b, lim)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, p := range d.pages(lim.MaxPages) {
		if out.Len() >= lim.MaxText {
			break
		}
		t := &textOut{max: lim.MaxText - out.Len()}
		d.run(d.contents(p.dict["Contents"]), p.resources, t, 0)
		out.WriteString(strings.TrimSpace(t.String()))
		out.WriteString("\n\n")
		if err := d.w.err(); err != nil {
			return "", err
		}
	}
	s := out.String()
	if len(s) > lim.MaxText {
		s = s[:lim.MaxText]
	}
	return strings.TrimSpace(s), nil
}

// contents joins a page's content streams.
func (d *doc) contents(o Object) []byte {
	var streams []*Stream
	switch v := d.resolve(o).(type) {
	case *Stream:
		streams = append(streams, v)
	case Array:
		for _, e := range v {
			if s, ok := d.resolve(e).(*Stream); ok {
				streams = append(streams, s)
			}
		}
	}
	var b []byte
	for _, s := range streams {
		data, err := d.decode(s)
		if err != nil {
			continue
		}
		b = append(append(b, data...), '\n')
	}
	return b
}
