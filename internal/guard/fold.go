// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"encoding/binary"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// Fold lowercases text into buf with every byte offset kept, so matches
// found in the result are matches in text. Detectors search the folded
// text with plain, case-sensitive patterns: Go's regexp is many times
// slower with (?i), and literal search is faster still.
//
// ok is false when lowercasing would change a rune's length (a handful
// of letters such as 'İ'); callers then fall back to a case-insensitive
// search of text.
func Fold(text string, buf []byte) (folded []byte, ok bool) {
	buf = buf[:0]
	for i := 0; i < len(text); {
		if i+8 <= len(text) {
			if x, ascii := fold8(text[i : i+8]); ascii {
				buf = binary.LittleEndian.AppendUint64(buf, x)
				i += 8
				continue
			}
		}
		c := text[i]
		if c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf = append(buf, c)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		l := unicode.ToLower(r)
		if utf8.RuneLen(l) != size || r == utf8.RuneError {
			if r == utf8.RuneError && size == 1 {
				buf = append(buf, c) // invalid byte: keep as is
				i++
				continue
			}
			return buf, false
		}
		buf = utf8.AppendRune(buf, l)
		i += size
	}
	return buf, true
}

const (
	ones = 0x0101010101010101
	high = 0x8080808080808080
)

// fold8 lowercases 8 ASCII bytes at once (SWAR): a byte gets 0x20 set
// when it lies in 'A'..'Z'. Bytes are below 0x80, so the additions
// never carry into a neighbour. ascii is false if any byte isn't ASCII.
func fold8(s string) (x uint64, ascii bool) {
	x = binary.LittleEndian.Uint64(unsafe.Slice(unsafe.StringData(s), 8))
	if x&high != 0 {
		return 0, false
	}
	geA := (x + (0x80-'A')*ones) & high   // byte >= 'A'
	gtZ := (x + (0x80-'Z'-1)*ones) & high // byte > 'Z'
	return x | (geA&^gtZ)>>2, true
}
