// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonsniff

import "encoding/binary"

// maxDepth bounds nesting so hostile input can't exhaust the stack.
const maxDepth = 512

type scanner struct {
	doc []byte
	pos int
	key int // start of the last member's key, set by member
}

func (s *scanner) eat(c byte) bool {
	if s.pos < len(s.doc) && s.doc[s.pos] == c {
		s.pos++
		return true
	}
	return false
}

func (s *scanner) skipSpace() {
	for s.pos < len(s.doc) {
		switch s.doc[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return
		}
	}
}

// end accepts only trailing whitespace after the root value.
func (s *scanner) end() error {
	s.skipSpace()
	if s.pos != len(s.doc) {
		return ErrSyntax
	}
	return nil
}

func (s *scanner) skipValue(depth int) error {
	if depth > maxDepth || s.pos >= len(s.doc) {
		return ErrSyntax
	}
	switch c := s.doc[s.pos]; {
	case c == '"':
		return s.skipString()
	case c == '{':
		return s.skipContainer('}', depth, true)
	case c == '[':
		return s.skipContainer(']', depth, false)
	case c == 't':
		return s.literal("true")
	case c == 'f':
		return s.literal("false")
	case c == 'n':
		return s.literal("null")
	case c == '-' || (c >= '0' && c <= '9'):
		return s.skipNumber()
	default:
		return ErrSyntax
	}
}

func (s *scanner) skipContainer(closer byte, depth int, object bool) error {
	s.pos++ // opener
	s.skipSpace()
	if s.eat(closer) {
		return nil
	}
	for {
		s.skipSpace()
		if object {
			if err := s.skipString(); err != nil {
				return err
			}
			s.skipSpace()
			if !s.eat(':') {
				return ErrSyntax
			}
			s.skipSpace()
		}
		if err := s.skipValue(depth + 1); err != nil {
			return err
		}
		s.skipSpace()
		if s.eat(',') {
			continue
		}
		if s.eat(closer) {
			return nil
		}
		return ErrSyntax
	}
}

func (s *scanner) skipString() error {
	if !s.eat('"') {
		return ErrSyntax
	}
	for s.pos < len(s.doc) {
		// Fast path: runs of ordinary bytes, the bulk of every prompt.
		doc, i := s.doc, s.pos
		for i+8 <= len(doc) && !special(binary.LittleEndian.Uint64(doc[i:])) {
			i += 8
		}
		for i < len(doc) && plain[doc[i]] {
			i++
		}
		if s.pos = i; i == len(doc) {
			break
		}
		c := doc[i]
		switch {
		case c == '"':
			s.pos++
			return nil
		case c == '\\':
			if s.pos+1 >= len(s.doc) {
				return ErrSyntax
			}
			if s.doc[s.pos+1] == 'u' {
				if s.pos+6 > len(s.doc) || !isHex4(s.doc[s.pos+2:s.pos+6]) {
					return ErrSyntax
				}
				s.pos += 6
				continue
			}
			switch s.doc[s.pos+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				s.pos += 2
			default:
				return ErrSyntax
			}
		case c < 0x20:
			return ErrSyntax // control characters must be escaped
		default:
			s.pos++
		}
	}
	return ErrSyntax
}

// plain marks bytes a JSON string holds as-is: not '"', '\\' or a
// control character.
var plain = func() (t [256]bool) {
	for c := 0x20; c < 256; c++ {
		t[c] = c != '"' && c != '\\'
	}
	return t
}()

// special reports whether any of 8 bytes is '"', '\\' or below 0x20,
// with the classic has-zero-byte trick per test. Bytes from 0x80 up are
// masked out; a borrow only spreads above a real hit, so the answer is
// exact.
func special(x uint64) bool {
	const ones, highs = 0x0101010101010101, 0x8080808080808080
	quote, slash := x^(ones*'"'), x^(ones*'\\')
	return ((x-ones*0x20)|(quote-ones)|(slash-ones))&^(x&quote&slash)&highs != 0
}

func isHex4(b []byte) bool {
	for _, c := range b {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (s *scanner) literal(word string) error {
	if len(s.doc)-s.pos < len(word) || string(s.doc[s.pos:s.pos+len(word)]) != word {
		return ErrSyntax
	}
	s.pos += len(word)
	return nil
}

// skipNumber follows the JSON number grammar: -?int frac? exp?
func (s *scanner) skipNumber() error {
	s.eat('-')
	if s.eat('0') {
		// no leading zeros
	} else if !s.digits() {
		return ErrSyntax
	}
	if s.eat('.') && !s.digits() {
		return ErrSyntax
	}
	if s.eat('e') || s.eat('E') {
		if !s.eat('+') {
			s.eat('-')
		}
		if !s.digits() {
			return ErrSyntax
		}
	}
	return nil
}

func (s *scanner) digits() bool {
	start := s.pos
	for s.pos < len(s.doc) && s.doc[s.pos] >= '0' && s.doc[s.pos] <= '9' {
		s.pos++
	}
	return s.pos > start
}
