// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import "strings"

// cmap is a ToUnicode CMap: code ranges by byte length, and what each
// code (or range of codes) means.
type cmap struct {
	lengths []int // the code lengths codespacerange declares
	single  map[string]string
	ranges  []bfRange
}

type bfRange struct {
	lo, hi []byte
	dst    []byte   // UTF-16BE of lo; later codes increment its last unit
	each   []string // or one destination per code
}

// parseCMap reads the bfchar and bfrange sections of a ToUnicode CMap;
// what it doesn't understand it skips.
func parseCMap(data []byte, w *work) *cmap {
	c := &cmap{single: map[string]string{}}
	l := &lexer{b: data}
	var stack []Object
	for w.step() {
		l.skipSpace()
		if l.pos >= len(l.b) {
			break
		}
		o, err := l.next()
		if err != nil {
			break
		}
		k, ok := o.(keyword)
		if !ok {
			if len(stack) < 1<<16 {
				stack = append(stack, o)
			}
			continue
		}
		switch k {
		case "endcodespacerange":
			for i := 0; i+1 < len(stack); i += 2 {
				if lo, ok := stack[i].(String); ok && len(lo) > 0 && len(lo) <= 4 {
					c.lengths = append(c.lengths, len(lo))
				}
			}
		case "endbfchar":
			for i := 0; i+1 < len(stack); i += 2 {
				src, ok1 := stack[i].(String)
				dst, ok2 := stack[i+1].(String)
				if ok1 && ok2 {
					c.single[string(src)] = utf16be(dst)
				}
			}
		case "endbfrange":
			for i := 0; i+2 < len(stack); i += 3 {
				lo, ok1 := stack[i].(String)
				hi, ok2 := stack[i+1].(String)
				if !ok1 || !ok2 || len(lo) != len(hi) || len(lo) == 0 {
					continue
				}
				r := bfRange{lo: lo, hi: hi}
				switch dst := stack[i+2].(type) {
				case String:
					r.dst = dst
				case Array:
					for _, e := range dst {
						s, _ := e.(String)
						r.each = append(r.each, utf16be(s))
					}
				}
				c.ranges = append(c.ranges, r)
			}
		}
		if strings.HasPrefix(string(k), "end") || strings.HasPrefix(string(k), "begin") {
			stack = stack[:0]
		}
	}
	return c
}

// decode appends the text of codes s; with no codespace declared, codes
// are two bytes for composite fonts and one byte otherwise. A code the
// CMap doesn't know goes to fallback (a simple font's encoding).
func (c *cmap) decode(s []byte, two bool, b *strings.Builder, fallback func(code []byte)) {
	for len(s) > 0 {
		n := c.match(s, two)
		code := s[:n]
		s = s[n:]
		if t, ok := c.single[string(code)]; ok {
			b.WriteString(t)
			continue
		}
		if !c.inRange(code) {
			if fallback != nil {
				fallback(code)
			}
			continue
		}
		for _, r := range c.ranges {
			if len(r.lo) != len(code) || string(code) < string(r.lo) || string(code) > string(r.hi) {
				continue
			}
			off := int(value(code) - value(r.lo))
			if r.each != nil {
				if off < len(r.each) {
					b.WriteString(r.each[off])
				}
				break
			}
			if len(r.dst) >= 2 {
				d := append([]byte(nil), r.dst...)
				last := int(d[len(d)-2])<<8 | int(d[len(d)-1]) + off
				d[len(d)-2], d[len(d)-1] = byte(last>>8), byte(last)
				b.WriteString(utf16be(d))
			}
			break
		}
	}
}

// match is the length of the next code: a simple font's codes are one
// byte, whatever the CMap declares (Word writes <0000> <FFFF> over
// one-byte mappings); else the shortest declared length that has a
// mapping, else the first declared one.
func (c *cmap) match(s []byte, two bool) int {
	if !two {
		return 1
	}
	if len(c.lengths) == 0 {
		if two && len(s) >= 2 {
			return 2
		}
		return 1
	}
	for _, n := range c.lengths {
		if n <= len(s) {
			if _, ok := c.single[string(s[:n])]; ok || c.inRange(s[:n]) {
				return n
			}
		}
	}
	return min(c.lengths[0], len(s))
}

func (c *cmap) inRange(code []byte) bool {
	for _, r := range c.ranges {
		if len(r.lo) == len(code) && string(code) >= string(r.lo) && string(code) <= string(r.hi) {
			return true
		}
	}
	return false
}

func value(b []byte) uint32 {
	var v uint32
	for _, c := range b {
		v = v<<8 | uint32(c)
	}
	return v
}
