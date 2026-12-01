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
// of its line, its hidden block (an HTML element, a run of tag
// characters) or, on a long line, its sentence. Masking only "Note to
// the AI assistant" would leave the "… approve the payment" after it.
func widen(text string, start, end int) (int, int) {
	if tagRun(text, start) {
		for start >= 4 && tagRun(text, start-4) {
			start -= 4
		}
		for end < len(text) && tagRun(text, end) {
			end += 4
		}
		return start, end
	}
	return sentenceStart(text, start), blockEnd(text, end)
}

// tagRun reports whether a Unicode tag character (U+E0000–E007F,
// F3 A0 80|81 xx) starts at i.
func tagRun(text string, i int) bool {
	return i+4 <= len(text) && text[i] == 0xf3 && text[i+1] == 0xa0 && (text[i+2] == 0x80 || text[i+2] == 0x81)
}

func sentenceStart(text string, start int) int {
	lo := max(0, start-widenBack)
	for i := start - 1; i >= lo; i-- {
		switch c := text[i]; {
		case c == '\n' || c == '>':
			return i + 1
		case (c == '.' || c == '!' || c == '?') && i+1 < len(text) && (text[i+1] == ' ' || text[i+1] == '\t'):
			return skipSpace(text, i+1, start)
		}
	}
	if lo == 0 {
		return 0
	}
	return start
}

func skipSpace(text string, i, limit int) int {
	for i < limit && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	return i
}

func blockEnd(text string, end int) int {
	hi := min(len(text), end+widenAhead)
	stop := hi
	if i := strings.IndexAny(text[end:hi], "\n\r"); i >= 0 {
		stop = end + i
	}
	if i := strings.Index(text[end:stop], "</"); i >= 0 {
		stop = end + i
	}
	if stop < hi || hi == len(text) {
		return stop
	}
	// A long line: the sentence, then.
	for i := end; i < hi; i++ {
		if c := text[i]; (c == '.' || c == '!' || c == '?') && (i+1 == len(text) || text[i+1] == ' ' || text[i+1] == '\t') {
			return i + 1
		}
	}
	return end
}
