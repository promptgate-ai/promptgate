// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"strings"
	"unicode/utf16"
)

// font turns the bytes of a text-showing string into text.
type font struct {
	widths
	cmap *cmap     // ToUnicode, when the font has one
	enc  [256]rune // a simple font's codes; 0: none
	two  bool      // a composite (Type0) font: two-byte codes by default
	ucs2 bool      // a predefined CMap whose codes are UTF-16 already
}

// fontCache keeps a document's fonts by object, read once.
func (d *doc) font(fonts Dict, name Name) *font {
	o := fonts[name]
	key := int64(-1)
	if r, ok := o.(Ref); ok {
		key = r.Num
		if f, ok := d.fonts()[key]; ok {
			return f
		}
	}
	f := d.readFont(d.dict(o))
	if key >= 0 {
		d.fonts()[key] = f
	}
	return f
}

func (d *doc) fonts() map[int64]*font {
	if d.fontCache == nil {
		d.fontCache = map[int64]*font{}
	}
	return d.fontCache
}

func (d *doc) readFont(fd Dict) *font {
	f := &font{}
	if fd == nil {
		f.enc = winAnsi
		return f
	}
	f.widths = d.readWidths(fd)
	if s, ok := d.resolve(fd["ToUnicode"]).(*Stream); ok {
		if data, err := d.decode(s); err == nil {
			f.cmap = parseCMap(data, d.w)
		}
	}
	if fd["Subtype"] == Name("Type0") {
		f.two = true
		if e, ok := d.resolve(fd["Encoding"]).(Name); ok {
			f.ucs2 = strings.Contains(string(e), "UCS2") || strings.Contains(string(e), "UTF16")
		}
		return f
	}
	f.enc = standard
	if fd["Subtype"] == Name("TrueType") {
		f.enc = winAnsi
	}
	switch e := d.resolve(fd["Encoding"]).(type) {
	case Name:
		f.enc = baseEncoding(e, f.enc)
	case Dict:
		if b, ok := d.resolve(e["BaseEncoding"]).(Name); ok {
			f.enc = baseEncoding(b, f.enc)
		}
		if diff, ok := d.resolve(e["Differences"]).(Array); ok {
			code := int64(0)
			for _, v := range diff {
				switch x := d.resolve(v).(type) {
				case int64:
					code = x
				case Name:
					if code >= 0 && code < 256 {
						f.enc[code] = glyphRune(string(x))
					}
					code++
				}
			}
		}
	}
	return f
}

func baseEncoding(n Name, def [256]rune) [256]rune {
	switch n {
	case "WinAnsiEncoding":
		return winAnsi
	case "MacRomanEncoding":
		return macRoman
	case "StandardEncoding":
		return standard
	case "PDFDocEncoding":
		return pdfDoc
	}
	return def
}

// decode turns a string operand into text; a nil font reads Latin-1.
func (f *font) decode(o Object) string {
	s, ok := o.(String)
	if !ok || len(s) == 0 {
		return ""
	}
	if f == nil {
		f = &font{enc: winAnsi}
	}
	var b strings.Builder
	switch {
	case f.cmap != nil && f.two:
		f.cmap.decode(s, true, &b, nil)
	case f.cmap != nil:
		f.cmap.decode(s, false, &b, func(code []byte) {
			if len(code) == 1 && f.enc[code[0]] != 0 {
				b.WriteRune(f.enc[code[0]])
			}
		})
	case f.ucs2:
		b.WriteString(utf16be(s))
	case f.two: // Identity-H without ToUnicode: the glyphs can't be named
	default:
		for _, c := range s {
			if r := f.enc[c]; r != 0 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// utf16be decodes UTF-16BE bytes.
func utf16be(s []byte) string {
	u := make([]uint16, 0, len(s)/2)
	for i := 0; i+1 < len(s); i += 2 {
		u = append(u, uint16(s[i])<<8|uint16(s[i+1]))
	}
	return string(utf16.Decode(u))
}
