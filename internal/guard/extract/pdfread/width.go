// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

// widths are a font's glyph widths in thousandths of the text size, for
// telling a gap between words from the next letter of the same word.
type widths struct {
	simple  [256]float64    // a simple font's, by code
	byCID   map[int]float64 // a composite font's
	dflt    float64         // a width not listed
	twoByte bool
}

func (d *doc) readWidths(fd Dict) widths {
	w := widths{dflt: 500}
	if fd["Subtype"] == Name("Type0") {
		w.twoByte, w.dflt, w.byCID = true, 1000, map[int]float64{}
		desc, _ := d.resolve(fd["DescendantFonts"]).(Array)
		if len(desc) == 0 {
			return w
		}
		cid := d.dict(desc[0])
		if v, ok := num(d.resolve(cid["DW"])); ok {
			w.dflt = v
		}
		arr, _ := d.resolve(cid["W"]).(Array)
		for i := 0; i+1 < len(arr) && len(w.byCID) < 1<<16; {
			first, ok := integer(d.resolve(arr[i]))
			if !ok {
				break
			}
			if list, ok := d.resolve(arr[i+1]).(Array); ok { // c [w1 w2 …]
				for k, v := range list {
					if x, ok := num(d.resolve(v)); ok {
						w.byCID[int(first)+k] = x
					}
				}
				i += 2
				continue
			}
			if i+2 >= len(arr) { // c_first c_last w
				break
			}
			last, _ := integer(d.resolve(arr[i+1]))
			x, _ := num(d.resolve(arr[i+2]))
			for c := first; c <= last && c-first < 1<<16; c++ {
				w.byCID[int(c)] = x
			}
			i += 3
		}
		return w
	}
	if desc := d.dict(fd["FontDescriptor"]); desc != nil {
		if v, ok := num(d.resolve(desc["MissingWidth"])); ok && v > 0 {
			w.dflt = v
		}
	}
	for i := range w.simple {
		w.simple[i] = w.dflt
	}
	first, _ := integer(d.resolve(fd["FirstChar"]))
	list, _ := d.resolve(fd["Widths"]).(Array)
	for k, v := range list {
		if c := first + int64(k); c >= 0 && c < 256 {
			if x, ok := num(d.resolve(v)); ok {
				w.simple[c] = x
			}
		}
	}
	return w
}

// advance is how far string s moves the text position, in text space
// units before the text matrix: glyph widths, character spacing tc and,
// on single-byte code 32, word spacing tw.
func (w *widths) advance(s []byte, size, tc, tw float64) float64 {
	var x float64
	if w.twoByte {
		for i := 0; i+1 < len(s); i += 2 {
			g, ok := w.byCID[int(s[i])<<8|int(s[i+1])]
			if !ok {
				g = w.dflt
			}
			x += g/1000*size + tc
		}
		return x
	}
	for _, c := range s {
		g := w.simple[c]
		if g == 0 && w.dflt == 0 {
			g = 500
		}
		x += g/1000*size + tc
		if c == ' ' {
			x += tw
		}
	}
	return x
}
