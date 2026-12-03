// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

// unLZW decodes LZWDecode: 9- to 12-bit codes, MSB first, 256 clears
// the table and 257 ends the data. With early (PDF's default), the code
// width grows one code before the table needs it, as TIFF does —
// compress/lzw only knows the other way.
func unLZW(b []byte, early bool, w *work) ([]byte, error) {
	const clear, eod = 256, 257
	var table [][]byte
	reset := func() {
		table = table[:0]
		for i := range 256 {
			table = append(table, []byte{byte(i)})
		}
		table = append(table, nil, nil)
	}
	reset()
	var out, prev []byte
	width, acc, bits := 9, uint32(0), 0
	for i := 0; i < len(b); i++ {
		acc = acc<<8 | uint32(b[i])
		bits += 8
		for bits >= width {
			code := int(acc >> (bits - width) & (1<<width - 1))
			bits -= width
			switch {
			case code == clear:
				reset()
				width, prev = 9, nil
				continue
			case code == eod:
				return out, nil
			}
			var entry []byte
			switch {
			case code < len(table) && table[code] != nil:
				entry = table[code]
			case code == len(table) && prev != nil: // the KwKwK case
				entry = append(append([]byte{}, prev...), prev[0])
			default:
				return out, nil // a broken code: what there is
			}
			out = append(out, entry...)
			if !w.inflated(0, len(out)) {
				return nil, ErrLimit
			}
			if prev != nil && len(table) < 4096 {
				table = append(table, append(append([]byte{}, prev...), entry[0]))
			}
			prev = entry
			// Late change (EarlyChange 0) widens once the table holds 512
			// entries; early change one entry before (compress/lzw: hi).
			next := len(table)
			if early {
				next++
			}
			switch {
			case next > 2047 && width < 12:
				width = 12
			case next > 1023 && width < 11:
				width = 11
			case next > 511 && width < 10:
				width = 10
			}
		}
	}
	return out, nil
}
