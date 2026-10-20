// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonsniff

import (
	"encoding/json"
	"errors"
)

// ErrNotArray is returned when a field expected to be an array is not.
var ErrNotArray = errors.New("jsonsniff: field is not an array")

// SetIfAbsent inserts "key": raw as the first member of the top-level
// object unless the key is already present. raw must be valid JSON. The
// boolean reports whether doc changed; the input is never modified.
func SetIfAbsent(doc []byte, key string, raw []byte) ([]byte, bool, error) {
	var f [1]Field
	if err := FindInto(doc, f[:], key); err != nil {
		return doc, false, err
	}
	if f[0].Found {
		return doc, false, nil
	}
	open := indexOpen(doc, '{')
	quoted, err := json.Marshal(key)
	if err != nil {
		return doc, false, err
	}
	member := make([]byte, 0, len(quoted)+len(raw)+2)
	member = append(append(append(member, quoted...), ':'), raw...)
	return insertFirst(doc, open, '}', member), true, nil
}

// Set makes "key": raw a top-level member: it replaces the value when
// the key is present (its last occurrence, the one readers use) and
// inserts it first otherwise. raw must be valid JSON.
func Set(doc []byte, key string, raw []byte) ([]byte, error) {
	var f [1]Field
	if err := FindInto(doc, f[:], key); err != nil {
		return doc, err
	}
	if f[0].Found {
		return Replace(doc, f[0], raw), nil
	}
	out, _, err := SetIfAbsent(doc, key, raw)
	return out, err
}

// Remove drops every top-level member named key. The input is never
// modified; doc comes back unchanged when the key is absent.
func Remove(doc []byte, key string) ([]byte, error) {
	s := scanner{doc: doc}
	more, err := s.open()
	var kept [][]byte
	removed := false
	for more {
		var k []byte
		var f Field
		if k, f, more, err = s.member(); err != nil {
			return doc, err
		}
		if string(k) == key {
			removed = true
			continue
		}
		kept = append(kept, doc[s.key:f.End])
	}
	if err != nil || !removed {
		return doc, err
	}
	out := make([]byte, 0, len(doc))
	out = append(out, '{')
	for i, m := range kept {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, m...)
	}
	return append(out, '}'), nil
}

// PrependToArray inserts raw as the first element of the array held by
// field f (as returned by Find). raw must be valid JSON.
func PrependToArray(doc []byte, f Field, raw []byte) ([]byte, error) {
	if !f.Found || f.End-f.Start < 2 || doc[f.Start] != '[' {
		return doc, ErrNotArray
	}
	return insertFirst(doc, f.Start, ']', raw), nil
}

// insertFirst places item right after the opener at position open, adding
// a separating comma when the container already has elements.
func insertFirst(doc []byte, open int, closer byte, item []byte) []byte {
	rest := open + 1
	for rest < len(doc) && isSpace(doc[rest]) {
		rest++
	}
	empty := rest < len(doc) && doc[rest] == closer
	out := make([]byte, 0, len(doc)+len(item)+1)
	out = append(out, doc[:open+1]...)
	out = append(out, item...)
	if !empty {
		out = append(out, ',')
	}
	return append(out, doc[open+1:]...)
}

func indexOpen(doc []byte, c byte) int {
	for i, b := range doc {
		if b == c {
			return i
		}
		if !isSpace(b) {
			break
		}
	}
	return -1 // unreachable for a document FindInto accepted
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }
