// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package restore puts redacted values back into answers: wherever a
// response repeats a token such as [[EMAIL_001]], the client receives
// the original value, in buffered answers and event streams alike.
package restore

import (
	"bytes"

	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/llm"
)

// Bytes returns b with every token of v replaced by its value, for a
// buffered JSON answer; b itself when there is nothing to restore.
func Bytes(v *guard.Vault, b []byte) []byte {
	if len(v.Pairs()) == 0 || !bytes.Contains(b, []byte("[[")) {
		return b
	}
	return newReplacer(v).replaceAll(nil, b)
}

// replacer swaps complete tokens for their values. Values are JSON-
// escaped: tokens appear inside JSON strings.
type replacer struct {
	values map[string][]byte // token → escaped value
	tokens []string
	max    int // longest token
}

func newReplacer(v *guard.Vault) *replacer {
	r := &replacer{values: map[string][]byte{}}
	for _, p := range v.Pairs() {
		q := llm.AppendJSONString(nil, p.Value)
		r.values[p.Token] = q[1 : len(q)-1]
		r.tokens = append(r.tokens, p.Token)
		r.max = max(r.max, len(p.Token))
	}
	return r
}

// tokenAt returns the token starting at b[0], if b starts with one.
func (r *replacer) tokenAt(b []byte) (string, bool) {
	if len(b) < 5 || b[0] != '[' || b[1] != '[' {
		return "", false
	}
	i := 2
	for i < len(b) && isTokenByte(b[i]) {
		i++
	}
	if i+1 >= len(b) || b[i] != ']' || b[i+1] != ']' {
		return "", false
	}
	_, ok := r.values[string(b[:i+2])]
	return string(b[:i+2]), ok
}

// replaceAll appends src to dst with every complete token replaced.
func (r *replacer) replaceAll(dst, src []byte) []byte {
	for {
		i := bytes.Index(src, []byte("[["))
		if i < 0 {
			return append(dst, src...)
		}
		dst = append(dst, src[:i]...)
		if t, ok := r.tokenAt(src[i:]); ok {
			dst = append(dst, r.values[t]...)
			src = src[i+len(t):]
			continue
		}
		dst = append(dst, src[i])
		src = src[i+1:]
	}
}

// partial returns the length of the longest suffix of b that a token
// starts with but doesn't complete: "[", "[[EMA", "[[EMAIL_001]".
func (r *replacer) partial(b []byte) int {
	from := max(0, len(b)-r.max)
	for i := from; i < len(b); i++ {
		if b[i] != '[' {
			continue
		}
		for _, t := range r.tokens {
			if len(b)-i < len(t) && string(b[i:]) == t[:len(b)-i] {
				return len(b) - i
			}
		}
	}
	return 0
}

// prefixOf reports whether s is a proper prefix of some token.
func (r *replacer) prefixOf(s []byte) bool {
	for _, t := range r.tokens {
		if len(s) < len(t) && string(s) == t[:len(s)] {
			return true
		}
	}
	return false
}

func isTokenByte(c byte) bool {
	return 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}
