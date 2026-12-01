// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
)

// ValueOptions say how InspectValue reads a JSON value.
type ValueOptions struct {
	// Role is the role every string counts as, for the guards' roles.
	Role string
	// Skip names members left out, with everything below them.
	Skip map[string]bool
	// Request: the value is what the caller sends, so request guards
	// (ip_allowlist, time_window) and size limits apply as well.
	Request bool
}

// InspectValue runs the content guards over every string of a JSON
// value — an MCP tool call's arguments or its result — as content of
// one role. Attachments are not read. A nil Set returns doc unchanged.
func (s *Set) InspectValue(doc []byte, o ValueOptions, r *Request) (Result, error) {
	res := Result{Body: doc}
	if s == nil {
		return res, nil
	}
	leaves := func(doc []byte, fn func(text, role string) (string, bool), _ func(Attachment) (string, bool)) ([]byte, error) {
		return walkLeaves(doc, o.Skip, func(text string) (string, bool) { return fn(text, o.Role) })
	}
	return s.inspect(doc, r, &res, o.Request, leaves, leaves)
}

// walkLeaves calls fn for every string value of a JSON document — not
// for member names — and replaces the string with what fn returns. The
// members named in skip are left out with everything below them.
// Unlike walk it knows no message structure: every string counts, with
// no role read from the document, as tool arguments and results need.
// The document is copied only when something is replaced.
func walkLeaves(doc []byte, skip map[string]bool, fn func(string) (string, bool)) ([]byte, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(doc), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	type frame struct {
		object  bool
		key     string // the member being read, in an object
		skipped bool
	}
	var stack []frame
	var out []byte
	changed := false
	last := 0
	for {
		kind := dec.PeekKind()
		// The decoder reads streams of values; a document is one.
		if kind != 0 && len(stack) == 0 && dec.InputOffset() > 0 {
			return nil, errSyntax
		}
		var top *frame
		if len(stack) > 0 {
			top = &stack[len(stack)-1]
		}
		// In an object, an even number of tokens read so far means a
		// member name comes next.
		name := false
		if top != nil && top.object {
			_, n := dec.StackIndex(dec.StackDepth())
			name = n%2 == 0
		}
		skipped := top != nil && (top.skipped || top.object && skip[top.key])
		switch kind {
		case 0:
			if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) || dec.InputOffset() == 0 {
				if err == nil || errors.Is(err, io.EOF) {
					err = errSyntax
				}
				return nil, err
			}
			if !changed {
				return doc, nil
			}
			return append(out, doc[last:]...), nil
		case '{', '[':
			if _, err := dec.ReadToken(); err != nil {
				return nil, err
			}
			stack = append(stack, frame{object: kind == '{', skipped: skipped})
		case '}', ']':
			if _, err := dec.ReadToken(); err != nil {
				return nil, err
			}
			stack = stack[:len(stack)-1]
		case '"':
			if name {
				tok, err := dec.ReadToken()
				if err != nil {
					return nil, err
				}
				top.key = tok.String()
				continue
			}
			raw, err := dec.ReadValue()
			if err != nil {
				return nil, err
			}
			if skipped {
				continue
			}
			end := int(dec.InputOffset())
			start := end - len(raw)
			text, _ := jsontext.AppendUnquote(nil, raw) // broken UTF-8 is read as U+FFFD
			if repl, ok := fn(string(text)); ok {
				out = append(out, doc[last:start]...)
				out, _ = jsontext.AppendQuote(out, repl) // broken UTF-8 becomes U+FFFD
				last, changed = end, true
			}
		default:
			if _, err := dec.ReadValue(); err != nil {
				return nil, err
			}
		}
	}
}
