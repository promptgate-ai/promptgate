// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unsafe"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// skipKeys hold structure, ids and binary data, never user content.
// Their values — strings or whole subtrees — are not inspected: tool
// definitions are written by developers, and base64 images would only
// cost time and produce false positives.
var skipKeys = map[string]bool{
	"model": true, "role": true, "type": true, "id": true, "object": true,
	"tool_call_id": true, "tool_use_id": true, "call_id": true,
	"media_type": true, "mime_type": true, "url": true, "image_url": true, "data": true,
	"file_data": true, "file_id": true, "detail": true,
	"tools": true, "tool_choice": true, "metadata": true, "response_format": true,
	"cache_control": true, "signature": true, "stream_options": true, "encoding_format": true,
}

var errSyntax = errors.New("request body is not valid JSON")

// walk calls fn for every content string of a JSON document, in order,
// with the role that wrote it. fn returns a replacement and whether to
// use it; the document is copied only when something is replaced.
//
// A message's role is read ahead of its content, wherever "role"
// stands in the object.
//
// att, when set, receives attachments instead of skipping them; it too
// may return a replacement.
func walk(doc []byte, fn func(s, role string) (string, bool), att func(Attachment) (string, bool)) ([]byte, error) {
	w := walker{doc: doc, fn: fn, att: att}
	w.skipSpace()
	if err := w.value(false, RoleUser, ""); err != nil {
		return nil, err
	}
	if w.skipSpace(); w.i != len(doc) {
		return nil, errSyntax
	}
	if w.out == nil {
		return doc, nil
	}
	return append(w.out, doc[w.last:]...), nil
}

type walker struct {
	doc   []byte
	i     int
	fn    func(string, string) (string, bool)
	att   func(Attachment) (string, bool)
	out   []byte // nil until the first replacement
	last  int    // doc offset copied to out so far
	depth int    // object nesting
}

func (w *walker) skipSpace() {
	for w.i < len(w.doc) {
		switch w.doc[w.i] {
		case ' ', '\t', '\n', '\r':
			w.i++
		default:
			return
		}
	}
}

// value parses one value; skip suppresses inspection of its strings.
// key is the key the value belongs to (the array's key for elements).
func (w *walker) value(skip bool, role, key string) error {
	if w.i >= len(w.doc) {
		return errSyntax
	}
	switch c := w.doc[w.i]; {
	case c == '{':
		return w.object(skip, role, key)
	case c == '[':
		return w.array(skip, role, key)
	case c == '"':
		start := w.i
		end, err := w.stringEnd()
		if err != nil {
			return err
		}
		if !skip {
			return w.inspect(start, end, role)
		}
		return nil
	default:
		start := w.i
		for w.i < len(w.doc) && !strings.ContainsRune(",]} \t\n\r", rune(w.doc[w.i])) {
			w.i++
		}
		if w.i == start {
			return errSyntax
		}
		return nil
	}
}

func (w *walker) object(skip bool, role, parent string) error {
	w.i++ // {
	objType := ""
	w.depth++
	defer func() { w.depth-- }()
	top := w.depth == 1
	if w.depth == 2 && !skip { // a message or an input item
		r, t := w.lookahead()
		switch {
		case r != "":
			role = roleOf(r)
		case t == "tool_result" || t == "function_call_output":
			role = RoleTool
		}
	}
	for first := true; ; first = false {
		w.skipSpace()
		if w.i < len(w.doc) && w.doc[w.i] == '}' && first {
			w.i++
			return nil
		}
		if w.i >= len(w.doc) || w.doc[w.i] != '"' {
			return errSyntax
		}
		ks := w.i
		ke, err := w.stringEnd()
		if err != nil {
			return err
		}
		key, err := unquote(w.doc[ks:ke])
		if err != nil {
			return err
		}
		w.skipSpace()
		if w.i >= len(w.doc) || w.doc[w.i] != ':' {
			return errSyntax
		}
		w.i++
		w.skipSpace()
		if key == "role" || key == "type" {
			if v, ok := w.peekString(); ok {
				switch {
				case key == "role":
					role = roleOf(v)
				case v == "tool_result" || v == "function_call_output":
					role, objType = RoleTool, v
				default:
					objType = v
				}
			}
		}
		vrole := role
		if top && (key == "system" || key == "instructions") {
			vrole = RoleSystem
		}
		if w.att != nil && !skip && isAttachment(key, objType, parent) && w.i < len(w.doc) && w.doc[w.i] == '"' {
			err = w.attachment(key, objType, vrole)
		} else {
			// image_url's object form holds the attachment in "url".
			skipThis := skipKeys[key] && !(key == "image_url" && w.att != nil)
			err = w.value(skip || skipThis, vrole, key)
		}
		if err != nil {
			return err
		}
		w.skipSpace()
		if w.i < len(w.doc) && w.doc[w.i] == ',' {
			w.i++
			continue
		}
		if w.i < len(w.doc) && w.doc[w.i] == '}' {
			w.i++
			return nil
		}
		return errSyntax
	}
}

func (w *walker) array(skip bool, role, key string) error {
	w.i++ // [
	for first := true; ; first = false {
		w.skipSpace()
		if w.i < len(w.doc) && w.doc[w.i] == ']' && first {
			w.i++
			return nil
		}
		if err := w.value(skip, role, key); err != nil {
			return err
		}
		w.skipSpace()
		if w.i < len(w.doc) && w.doc[w.i] == ',' {
			w.i++
			continue
		}
		if w.i < len(w.doc) && w.doc[w.i] == ']' {
			w.i++
			return nil
		}
		return errSyntax
	}
}

// stringEnd moves past a string literal and returns its end offset. It
// jumps from quote to quote; a quote ends the string unless an odd
// number of backslashes precedes it.
func (w *walker) stringEnd() (int, error) {
	for j := w.i + 1; ; j++ {
		k := bytes.IndexByte(w.doc[j:], '"')
		if k < 0 {
			return 0, errSyntax
		}
		j += k
		n := 0
		for b := j - 1; b > w.i && w.doc[b] == '\\'; b-- {
			n++
		}
		if n%2 == 0 {
			w.i = j + 1
			return w.i, nil
		}
	}
}

// peekString reads the string literal at the cursor without moving it.
func (w *walker) peekString() (string, bool) {
	if w.i >= len(w.doc) || w.doc[w.i] != '"' {
		return "", false
	}
	save := w.i
	end, err := w.stringEnd()
	w.i = save
	if err != nil {
		return "", false
	}
	s, err := unquote(w.doc[save:end])
	return s, err == nil
}

func (w *walker) inspect(start, end int, role string) error {
	s, err := unquote(w.doc[start:end])
	if err != nil {
		return err
	}
	if repl, ok := w.fn(s, role); ok {
		w.replace(start, end, repl)
	}
	return nil
}

func (w *walker) attachment(key, objType, role string) error {
	start := w.i
	end, err := w.stringEnd()
	if err != nil {
		return err
	}
	s, err := unquote(w.doc[start:end])
	if err != nil {
		return err
	}
	if repl, ok := w.att(Attachment{Key: key, Value: s, Type: objType, Role: role}); ok {
		w.replace(start, end, repl)
	}
	return nil
}

// replace swaps the string literal at doc[start:end] for repl.
func (w *walker) replace(start, end int, repl string) {
	if w.out == nil {
		w.out = make([]byte, 0, len(w.doc)+64)
	}
	w.out = append(w.out, w.doc[w.last:start]...)
	w.out = llm.AppendJSONString(w.out, repl)
	w.last = end
}

// unquote decodes a string literal. Most have no escapes; those are
// returned as a view of the document, which is never modified.
func unquote(lit []byte) (string, error) {
	inner := lit[1 : len(lit)-1]
	if bytes.IndexByte(inner, '\\') >= 0 {
		var s string
		if err := json.Unmarshal(lit, &s); err != nil {
			return "", errSyntax
		}
		return s, nil
	}
	return unsafe.String(unsafe.SliceData(inner), len(inner)), nil
}
