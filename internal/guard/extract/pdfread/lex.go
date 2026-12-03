// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"strconv"
)

// keyword is a bare word that isn't true, false or null: obj, R,
// stream, and the operators of content streams (Tj, BT …).
type keyword string

// maxDepth bounds nested arrays and dictionaries.
const maxDepth = 64

// lexer reads PDF objects from b.
type lexer struct {
	b     []byte
	pos   int
	depth int
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// skipSpace moves past whitespace and comments.
func (l *lexer) skipSpace() {
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		switch {
		case isSpace(c):
			l.pos++
		case c == '%':
			for l.pos < len(l.b) && l.b[l.pos] != '\n' && l.b[l.pos] != '\r' {
				l.pos++
			}
		default:
			return
		}
	}
}

// word reads a run of regular characters.
func (l *lexer) word() string {
	start := l.pos
	for l.pos < len(l.b) && !isSpace(l.b[l.pos]) && !isDelim(l.b[l.pos]) {
		l.pos++
	}
	return string(l.b[start:l.pos])
}

// next reads one object, or a keyword. A number followed by another
// and R is a Ref.
func (l *lexer) next() (Object, error) {
	l.skipSpace()
	if l.pos >= len(l.b) {
		return nil, ErrSyntax
	}
	switch c := l.b[l.pos]; {
	case c == '/':
		l.pos++
		return Name(unescapeName(l.word())), nil
	case c == '(':
		return l.literal()
	case c == '<' && l.pos+1 < len(l.b) && l.b[l.pos+1] == '<':
		l.pos += 2
		return l.dict()
	case c == '<':
		return l.hex()
	case c == '[':
		l.pos++
		return l.array()
	case c == ']' || c == '>' || c == ')' || c == '{' || c == '}':
		l.pos++
		return keyword(string(c)), nil
	}
	w := l.word()
	if w == "" { // a lone delimiter we don't use
		l.pos++
		return keyword(""), nil
	}
	switch w {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}
	if n, ok := number(w); ok {
		if i, isInt := n.(int64); isInt && i >= 0 {
			if ref, ok := l.ref(i); ok {
				return ref, nil
			}
		}
		return n, nil
	}
	return keyword(w), nil
}

// ref looks for "gen R" after an object number, without moving
// otherwise.
func (l *lexer) ref(numObj int64) (Ref, bool) {
	save := l.pos
	l.skipSpace()
	g := l.word()
	gen, err := strconv.ParseInt(g, 10, 64)
	if err != nil || gen < 0 {
		l.pos = save
		return Ref{}, false
	}
	l.skipSpace()
	if l.pos < len(l.b) && l.b[l.pos] == 'R' && (l.pos+1 == len(l.b) || isSpace(l.b[l.pos+1]) || isDelim(l.b[l.pos+1])) {
		l.pos++
		return Ref{numObj, gen}, true
	}
	l.pos = save
	return Ref{}, false
}

// number reads an integer or real; PDF allows "+5", "-.5", "4." .
func number(w string) (Object, bool) {
	if w == "" || !(w[0] >= '0' && w[0] <= '9' || w[0] == '-' || w[0] == '+' || w[0] == '.') {
		return nil, false
	}
	if i, err := strconv.ParseInt(w, 10, 64); err == nil {
		return i, true
	}
	if f, err := strconv.ParseFloat(w, 64); err == nil {
		return f, true
	}
	if w == "-" || w == "+" || w == "." || w == "-." {
		return int64(0), true
	}
	return nil, false
}

func (l *lexer) array() (Object, error) {
	if l.depth++; l.depth > maxDepth {
		return nil, ErrLimit
	}
	defer func() { l.depth-- }()
	var a Array
	for {
		l.skipSpace()
		if l.pos >= len(l.b) {
			return a, ErrSyntax
		}
		if l.b[l.pos] == ']' {
			l.pos++
			return a, nil
		}
		o, err := l.next()
		if err != nil {
			return a, err
		}
		if k, ok := o.(keyword); ok && (k == ">" || k == ")") {
			continue // stray delimiter: skip it
		}
		a = append(a, o)
	}
}

func (l *lexer) dict() (Object, error) {
	if l.depth++; l.depth > maxDepth {
		return nil, ErrLimit
	}
	defer func() { l.depth-- }()
	d := Dict{}
	for {
		l.skipSpace()
		if l.pos+1 < len(l.b) && l.b[l.pos] == '>' && l.b[l.pos+1] == '>' {
			l.pos += 2
			return d, nil
		}
		if l.pos >= len(l.b) {
			return d, ErrSyntax
		}
		k, err := l.next()
		if err != nil {
			return d, err
		}
		key, ok := k.(Name)
		if !ok {
			continue // a broken entry: look for the next key
		}
		v, err := l.next()
		if err != nil {
			return d, err
		}
		if kw, ok := v.(keyword); ok && kw == ">" { // "/Key>>": value missing
			l.pos--
			continue
		}
		d[key] = v
	}
}

// unescapeName resolves #hh in a name.
func unescapeName(s string) string {
	if !containsByte(s, '#') {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(v))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

func containsByte(s string, c byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return true
		}
	}
	return false
}
