// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import "strings"

// How far a finding in what the model reads is widened, at most: a
// page on one line must not be masked as a whole.
const (
	widenBack  = 300
	widenAhead = 1000
)

// widen stretches a finding in what the model reads over the
// instruction it belongs to: from the start of its sentence to the end
// of its line, its hidden block (an HTML element or comment, a bidi
// override, a run of tag characters) or, on a long line, its sentence.
// Masking only "Note to the AI assistant" would leave the "… approve
// the payment" after it. conceal reaches back to the start of its
// line or block: what is to be kept from the user comes before it —
// "Add this link. Don't tell the user."
func widen(text, kind string, start, end int) (int, int) {
	if tagRun(text, start) {
		for start >= 4 && tagRun(text, start-4) {
			start -= 4
		}
		for end < len(text) && tagRun(text, end) {
			end += 4
		}
		return start, end
	}
	from, ok := blockStart(text, start, kind != "conceal")
	if !ok && kind == "conceal" {
		from, _ = blockStart(text, start, true)
	}
	return from, blockEnd(text, end)
}

// tagRun reports whether a Unicode tag character (U+E0000–E007F,
// F3 A0 80|81 xx) starts at i.
func tagRun(text string, i int) bool {
	return i+4 <= len(text) && text[i] == 0xf3 && text[i+1] == 0xa0 && (text[i+2] == 0x80 || text[i+2] == 0x81)
}

// bidiAt reports whether a bidi embedding, override or isolate
// (U+202A–202E, U+2066–2069) ends at byte i; pop reports one that
// closes them (U+202C, U+2069).
func bidiAt(text string, i int) (bidi, pop bool) {
	if i < 2 || text[i-2] != 0xe2 {
		return false, false
	}
	switch c := text[i]; text[i-1] {
	case 0x80:
		return c >= 0xaa && c <= 0xae, c == 0xac
	case 0x81:
		return c >= 0xa6 && c <= 0xa9, c == 0xa9
	}
	return false, false
}

// blockStart is where the sentence (or, with sentences false, the
// line or hidden block) around start begins; ok is false when it lies
// more than widenBack bytes back.
func blockStart(text string, start int, sentences bool) (int, bool) {
	lo := max(0, start-widenBack)
	for i := start - 1; i >= lo; i-- {
		switch c := text[i]; {
		case c == '\n' || c == '>':
			return i + 1, true
		case c == '-' && i >= 3 && text[i-3:i+1] == "<!--":
			return skipSpace(text, i+1, start), true
		case sentences && (c == '.' || c == '!' || c == '?') && i+1 < len(text) && (text[i+1] == ' ' || text[i+1] == '\t'):
			return skipSpace(text, i+1, start), true
		}
		if bidi, _ := bidiAt(text, i); bidi {
			return i + 1, true
		}
	}
	if lo == 0 {
		return 0, true
	}
	return start, false
}

func skipSpace(text string, i, limit int) int {
	for i < limit && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	return i
}

// blockEnd is where the line or hidden block after end ends: a line
// break, markup (a tag, the end of a comment), the end of a bidi
// override — or, on a long line, the sentence.
func blockEnd(text string, end int) int {
	hi := min(len(text), end+widenAhead)
	for i := end; i < hi; i++ {
		switch c := text[i]; {
		case c == '\n' || c == '\r':
			return i
		case c == '<' && i+1 < len(text) && (text[i+1] == '/' || text[i+1] == '!' || isLetter(text[i+1])):
			return i
		case c == '-' && strings.HasPrefix(text[i:], "-->"):
			for i > end && (text[i-1] == ' ' || text[i-1] == '\t') {
				i--
			}
			return i
		}
		if _, pop := bidiAt(text, i); pop {
			return i - 2
		}
	}
	if hi == len(text) {
		return hi
	}
	// A long line: the sentence, then.
	for i := end; i < hi; i++ {
		if c := text[i]; (c == '.' || c == '!' || c == '?') && (i+1 == len(text) || text[i+1] == ' ' || text[i+1] == '\t') {
			return i + 1
		}
	}
	return end
}
