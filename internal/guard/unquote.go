// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"bytes"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// unquote decodes a string literal. Most have no escapes; those are
// returned as a view of the document, which is never modified. The rest
// are decoded here rather than by encoding/json, which is several times
// slower — tool output full of \u001b is common in agent traffic. Raw
// control characters are left for the provider to reject, as before.
func unquote(lit []byte) (string, error) {
	inner := lit[1 : len(lit)-1]
	i := bytes.IndexByte(inner, '\\')
	if i < 0 {
		return unsafe.String(unsafe.SliceData(inner), len(inner)), nil
	}
	out := make([]byte, 0, len(inner))
	for {
		out = append(out, inner[:i]...)
		inner = inner[i:]
		if len(inner) < 2 {
			return "", errSyntax
		}
		n := 2
		switch c := inner[1]; c {
		case '"', '\\', '/':
			out = append(out, c)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			r, ok := hex4(inner[2:])
			if !ok {
				return "", errSyntax
			}
			n = 6
			if utf16.IsSurrogate(r) {
				if len(inner) >= 12 && inner[6] == '\\' && inner[7] == 'u' {
					if r2, ok := hex4(inner[8:12]); ok {
						if d := utf16.DecodeRune(r, r2); d != utf8.RuneError {
							r, n = d, 12
						}
					}
				}
				if n == 6 {
					r = utf8.RuneError // a lone surrogate, as encoding/json does
				}
			}
			out = utf8.AppendRune(out, r)
		default:
			return "", errSyntax
		}
		inner = inner[n:]
		if i = bytes.IndexByte(inner, '\\'); i < 0 {
			return string(append(out, inner...)), nil
		}
	}
}

// hex4 reads four hex digits.
func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case 'a' <= c && c <= 'f':
			c -= 'a' - 10
		case 'A' <= c && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, false
		}
		r = r<<4 | rune(c)
	}
	return r, true
}
