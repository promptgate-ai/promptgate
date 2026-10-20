// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configedit

import (
	"strings"

	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// restore lays an encoded document out like the original: the YAML
// encoder drops blank lines and re-aligns line comments, so lines whose
// content didn't change are taken from the original as they were, with
// the blank lines that preceded them. Only changed lines take the
// encoder's layout.
func restore(orig, out []byte) []byte {
	if len(orig) == 0 {
		return out
	}
	o := Lines(orig)
	var lines []string // non-blank original lines
	var blanks []int   // blank lines before each of them
	n := 0
	for _, l := range o {
		if strings.TrimSpace(l) == "" {
			n++
			continue
		}
		lines = append(lines, l)
		blanks = append(blanks, n)
		n = 0
	}
	trailing := n
	nl := Lines(out)
	d := textdiff.Lines(normalize(lines), normalize(nl))
	var b strings.Builder
	first := true
	for _, l := range d {
		switch l.Op {
		case textdiff.Equal:
			if !first {
				b.WriteString(strings.Repeat("\n", blanks[l.A-1]))
			}
			b.WriteString(lines[l.A-1])
		case textdiff.Insert:
			b.WriteString(nl[l.B-1])
		default:
			continue
		}
		b.WriteByte('\n')
		first = false
	}
	if b.Len() > 0 {
		b.WriteString(strings.Repeat("\n", trailing))
	}
	return []byte(b.String())
}

// normalize collapses the gap before a line comment — the one thing
// the encoder lays out differently in an unchanged line — so
// "a: 1   # x" and "a: 1 # x" compare equal. Spaces anywhere else are
// content and must count.
func normalize(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l
		c := commentAt(l)
		if c <= 0 {
			continue
		}
		code := strings.TrimRight(l[:c], " \t")
		if code != "" {
			out[i] = code + " " + l[c:]
		}
	}
	return out
}

// commentAt finds a line comment: a # after whitespace, outside quotes;
// -1 when there is none.
func commentAt(l string) int {
	var quote byte
	for i := 0; i < len(l); i++ {
		switch c := l[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && i > 0 && (l[i-1] == ' ' || l[i-1] == '\t'):
			return i
		}
	}
	return -1
}
