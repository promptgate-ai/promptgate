// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"fmt"
	"strings"
)

// Template is a prompt compiled at load into literal text and
// placeholders. Rendering only concatenates: there is no logic and no
// re-parsing, so a variable's value can never become a placeholder.
//
//	{{ name }}   the value of variable name (spaces optional)
//	\{{          a literal {{
//
// Any other "{{" is literal text.
type Template struct {
	segs []segment
	size int // literal bytes, to size the output
}

type segment struct {
	lit string
	ref int // index into the value slice; -1 for literal text
}

// parseTemplate compiles s. index maps a placeholder name to its value
// index, or reports false for an unknown name.
func parseTemplate(s string, index func(string) (int, bool)) (*Template, error) {
	t := &Template{}
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			t.segs = append(t.segs, segment{lit: lit.String(), ref: -1})
			t.size += lit.Len()
			lit.Reset()
		}
	}
	for i := 0; i < len(s); {
		if s[i] == '\\' && strings.HasPrefix(s[i+1:], "{{") {
			lit.WriteString("{{")
			i += 3
			continue
		}
		if !strings.HasPrefix(s[i:], "{{") {
			lit.WriteByte(s[i])
			i++
			continue
		}
		name, n, ok := placeholder(s[i:])
		if !ok {
			lit.WriteString("{{")
			i += 2
			continue
		}
		ref, known := index(name)
		if !known {
			return nil, fmt.Errorf("{{ %s }} is not a declared variable", name)
		}
		flush()
		t.segs = append(t.segs, segment{ref: ref})
		i += n
	}
	flush()
	return t, nil
}

// placeholder reads "{{ name }}" at the start of s and returns the name
// and the length consumed.
func placeholder(s string) (string, int, bool) {
	end := strings.Index(s, "}}")
	if end < 0 {
		return "", 0, false
	}
	name := strings.TrimSpace(s[2:end])
	if !varNameRE.MatchString(name) {
		return "", 0, false
	}
	return name, end + 2, true
}

// Render writes the template with vals substituted.
func (t *Template) Render(vals []string) string {
	if t == nil {
		return ""
	}
	n := t.size
	for _, s := range t.segs {
		if s.ref >= 0 {
			n += len(vals[s.ref])
		}
	}
	var b strings.Builder
	b.Grow(n)
	for _, s := range t.segs {
		if s.ref < 0 {
			b.WriteString(s.lit)
		} else {
			b.WriteString(vals[s.ref])
		}
	}
	return b.String()
}

// Uses reports whether the template references value index ref.
func (t *Template) Uses(ref int) bool {
	if t == nil {
		return false
	}
	for _, s := range t.segs {
		if s.ref == ref {
			return true
		}
	}
	return false
}

// Empty reports whether the template renders nothing.
func (t *Template) Empty() bool { return t == nil || len(t.segs) == 0 }
