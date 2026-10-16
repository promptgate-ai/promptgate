// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package jsonsniff reads and rewrites single top-level fields of a JSON
// object without decoding the document. The proxy uses it on the hot path
// to learn the `model` and `stream` of a request in one linear scan with
// zero allocations, instead of unmarshalling the whole body.
package jsonsniff

import (
	"bytes"
	"encoding/json"
	"errors"
)

// ErrNotObject is returned when the document is not a JSON object.
var ErrNotObject = errors.New("jsonsniff: body is not a JSON object")

// ErrSyntax is returned for malformed JSON.
var ErrSyntax = errors.New("jsonsniff: malformed JSON")

// Field locates one top-level member value inside the document.
type Field struct {
	// Start and End delimit the raw value bytes, quotes included for
	// strings: doc[Start:End].
	Start, End int
	// Found is false when the key is absent.
	Found bool
}

// Raw returns the raw value bytes.
func (f Field) Raw(doc []byte) []byte { return doc[f.Start:f.End] }

// Find locates the top-level members named in keys. The result has one
// Field per key, in the same order. Nested objects are skipped, so a
// `model` inside `messages` never matches.
func Find(doc []byte, keys ...string) ([]Field, error) {
	out := make([]Field, len(keys))
	return out, FindInto(doc, out, keys...)
}

// FindInto is Find without the allocation; len(out) must equal len(keys).
func FindInto(doc []byte, out []Field, keys ...string) error {
	s := scanner{doc: doc}
	s.skipSpace()
	if !s.eat('{') {
		return ErrNotObject
	}
	s.skipSpace()
	if s.eat('}') {
		return s.end()
	}
	for {
		s.skipSpace()
		kStart := s.pos
		if err := s.skipString(); err != nil {
			return err
		}
		key := doc[kStart+1 : s.pos-1]
		if bytes.IndexByte(key, '\\') >= 0 {
			// Rare: escaped key such as "mod\u0065l". Decode it so it can't
			// smuggle a field past the proxy.
			var k string
			if err := json.Unmarshal(doc[kStart:s.pos], &k); err != nil {
				return ErrSyntax
			}
			key = []byte(k)
		}
		s.skipSpace()
		if !s.eat(':') {
			return ErrSyntax
		}
		s.skipSpace()
		vStart := s.pos
		if err := s.skipValue(0); err != nil {
			return err
		}
		for i, k := range keys {
			// Last occurrence wins, exactly like encoding/json and the
			// upstream providers — a duplicate key can't bypass checks.
			if string(key) == k { // no alloc: compiler-optimised comparison
				out[i] = Field{Start: vStart, End: s.pos, Found: true}
			}
		}
		s.skipSpace()
		if s.eat(',') {
			continue
		}
		if s.eat('}') {
			return s.end()
		}
		return ErrSyntax
	}
}

// String returns the value of a field holding a JSON string. Plain
// strings are sliced without decoding; strings with escape sequences take
// the slow path through encoding/json. ok is false for non-strings.
func (f Field) String(doc []byte) (s string, ok bool) {
	if !f.Found || f.End-f.Start < 2 || doc[f.Start] != '"' {
		return "", false
	}
	raw := doc[f.Start+1 : f.End-1]
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw), true
	}
	if err := json.Unmarshal(doc[f.Start:f.End], &s); err != nil {
		return "", false
	}
	return s, true
}

// Bool reports a field holding the literal true.
func (f Field) Bool(doc []byte) bool {
	return f.Found && f.End-f.Start == 4 && string(doc[f.Start:f.End]) == "true"
}

// Replace returns a copy of doc with the field's value replaced by raw.
func Replace(doc []byte, f Field, raw []byte) []byte {
	out := make([]byte, 0, len(doc)-(f.End-f.Start)+len(raw))
	out = append(out, doc[:f.Start]...)
	out = append(out, raw...)
	return append(out, doc[f.End:]...)
}
