// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"bytes"
	"strings"
)

// textOut collects a page's text: words separated by one space, lines
// by one line break, as the text's positions say.
type textOut struct {
	strings.Builder
	max int
	// The end of the last text shown, in user space, and its size.
	x, y, size float64
	placed     bool
}

func (t *textOut) write(s string) {
	if t.Len()+len(s) > t.max {
		s = s[:max(0, t.max-t.Len())]
	}
	t.WriteString(s)
}

func (t *textOut) last() byte {
	if t.Len() == 0 {
		return '\n'
	}
	s := t.String()
	return s[len(s)-1]
}

func (t *textOut) space() {
	if b := t.last(); b != ' ' && b != '\n' {
		t.write(" ")
	}
}

func (t *textOut) newline() {
	if t.last() == ' ' {
		s := t.String()
		t.Reset()
		t.WriteString(s[:len(s)-1])
	}
	if t.last() != '\n' {
		t.write("\n")
	}
}

// at separates text that starts at x, y (size high) from what came
// before: another line breaks the line; a gap wider than a fifth of the
// size, or a jump back, separates words.
func (t *textOut) at(x, y, size float64) {
	if t.placed {
		h := max(size, t.size, 1)
		switch dx := x - t.x; {
		case abs64(y-t.y) > h*0.5:
			t.newline()
		case dx > h*0.2 || dx < -h:
			t.space()
		}
	}
	t.size = size
}

func abs64(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// textState is what the text operators set.
type textState struct {
	tm, tlm              [6]float64 // text matrix and line matrix
	size, tc, tw, th, tl float64
	f                    *font
}

var identity = [6]float64{1, 0, 0, 1, 0, 0}

// translate moves the line matrix by tx, ty in text space and starts a
// line there.
func (s *textState) translate(tx, ty float64) {
	m := &s.tlm
	m[4] += tx*m[0] + ty*m[2]
	m[5] += tx*m[1] + ty*m[3]
	s.tm = s.tlm
}

// show writes a string at the current position and moves past it.
func (s *textState) show(o Object, t *textOut) {
	str, ok := o.(String)
	if !ok {
		return
	}
	scale := abs64(s.tm[3]) * s.size
	if scale == 0 {
		scale = abs64(s.tm[0]) * s.size
	}
	t.at(s.tm[4], s.tm[5], scale)
	t.write(s.f.decode(str))
	var adv float64
	if s.f != nil {
		adv = s.f.advance(str, s.size, s.tc, s.tw)
	} else {
		adv = float64(len(str)) * 0.5 * s.size
	}
	s.move(adv * s.th)
	t.x, t.y, t.placed = s.tm[4], s.tm[5], true
}

// move advances the text matrix by tx text space units.
func (s *textState) move(tx float64) {
	s.tm[4] += tx * s.tm[0]
	s.tm[5] += tx * s.tm[1]
}

// run interprets a content stream for its text: the text operators,
// fonts from res, and form XObjects, depth levels deep at most.
func (d *doc) run(data []byte, res Dict, t *textOut, depth int) {
	if depth > 8 || len(data) == 0 {
		return
	}
	fonts := d.dict(res["Font"])
	st := textState{tm: identity, tlm: identity, size: 1, th: 1}
	var stack []Object
	l := &lexer{b: data}
	for t.Len() < t.max && d.w.step() {
		l.skipSpace()
		if l.pos >= len(l.b) {
			return
		}
		o, err := l.next()
		if err != nil {
			return
		}
		op, isOp := o.(keyword)
		if !isOp {
			if len(stack) < 64 {
				stack = append(stack, o)
			}
			continue
		}
		args := stack
		stack = stack[:0]
		n := func(i int) float64 {
			if i >= len(args) {
				return 0
			}
			v, _ := num(args[i])
			return v
		}
		switch op {
		case "BT":
			st.tm, st.tlm = identity, identity
		case "Tf":
			if len(args) == 2 {
				if name, ok := args[0].(Name); ok {
					st.f = d.font(fonts, name)
				}
				st.size = n(1)
			}
		case "Tc":
			st.tc = n(0)
		case "Tw":
			st.tw = n(0)
		case "Tz":
			st.th = n(0) / 100
		case "TL":
			st.tl = n(0)
		case "Td":
			st.translate(n(0), n(1))
		case "TD":
			st.tl = -n(1)
			st.translate(n(0), n(1))
		case "Tm":
			if len(args) == 6 {
				for i := range 6 {
					st.tlm[i] = n(i)
				}
				st.tm = st.tlm
			}
		case "T*":
			st.translate(0, -st.tl)
		case "Tj":
			if len(args) == 1 {
				st.show(args[0], t)
			}
		case "'", "\"":
			if op == "\"" && len(args) == 3 {
				st.tw, st.tc = n(0), n(1)
			}
			st.translate(0, -st.tl)
			if len(args) > 0 {
				st.show(args[len(args)-1], t)
			}
		case "TJ":
			if len(args) == 1 {
				arr, _ := args[0].(Array)
				for _, e := range arr {
					if v, ok := num(e); ok {
						st.move(-v / 1000 * st.size * st.th)
						continue
					}
					st.show(e, t)
				}
			}
		case "Do":
			if len(args) == 1 {
				d.form(args[0], res, t, depth)
			}
		case "BI":
			skipInlineImage(l)
		}
	}
}

// form runs a form XObject named in the resources.
func (d *doc) form(name Object, res Dict, t *textOut, depth int) {
	n, ok := name.(Name)
	if !ok {
		return
	}
	s, ok := d.resolve(d.dict(res["XObject"])[n]).(*Stream)
	if !ok || s.Dict["Subtype"] != Name("Form") {
		return
	}
	data, err := d.decode(s)
	if err != nil {
		return
	}
	inner := d.dict(s.Dict["Resources"])
	if inner == nil {
		inner = res
	}
	t.space()
	d.run(data, inner, t, depth+1)
	t.space()
}

// skipInlineImage moves past "… ID <binary> EI": the image data could
// look like anything.
func skipInlineImage(l *lexer) {
	i := bytes.Index(l.b[l.pos:], []byte("ID"))
	if i < 0 {
		l.pos = len(l.b)
		return
	}
	start := l.pos + i + 2
	for j := start; j+2 <= len(l.b); j++ {
		if l.b[j] == 'E' && l.b[j+1] == 'I' && isSpace(l.b[j-1]) && (j+2 == len(l.b) || isSpace(l.b[j+2]) || isDelim(l.b[j+2])) {
			l.pos = j + 2
			return
		}
	}
	l.pos = len(l.b)
}
