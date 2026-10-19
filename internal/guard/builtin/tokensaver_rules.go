// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"
)

// stripANSI removes what only a terminal can use: escape sequences
// (colours, cursor movement, window titles, hyperlinks), control
// characters, backspace overstrikes, and the states of a progress bar
// that a lone carriage return overwrote. Tabs, newlines and CRLF stay.
func stripANSI(text string) string {
	if !hasControl(text) {
		return text
	}
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		// Copy the run up to the next control byte in one go.
		j := i
		for j < len(text) && text[j] >= 0x20 && text[j] != 0x7f {
			j++
		}
		out = append(out, text[i:j]...)
		if i = j; i == len(text) {
			break
		}
		switch c := text[i]; {
		case c == 0x1b:
			i = escapeEnd(text, i) - 1
		case c == '\r' && i+1 < len(text) && text[i+1] == '\n', c == '\t', c == '\n':
			out = append(out, c)
		case c == '\r': // the line is redrawn: keep what is drawn last
			if i+1 < len(text) && text[i+1] != '\r' && text[i+1] != '\n' {
				out = out[:bytes.LastIndexByte(out, '\n')+1]
			}
		case c == '\b':
			if len(out) > 0 && out[len(out)-1] != '\n' {
				_, n := utf8.DecodeLastRune(out)
				out = out[:len(out)-n]
			}
		}
	}
	return view(out)
}

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 && c != '\n' && c != '\t' || c == 0x7f {
			if c == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				continue
			}
			return true
		}
	}
	return false
}

// escapeEnd returns the offset after the escape sequence at s[i]:
// CSI (ESC [ … final), OSC (ESC ] … BEL or ST), DCS/SOS/PM/APC
// (… ST), or ESC and one more byte.
func escapeEnd(s string, i int) int {
	if i+1 >= len(s) {
		return len(s)
	}
	switch s[i+1] {
	case '[':
		for j := i + 2; j < len(s); j++ {
			if s[j] >= 0x40 && s[j] <= 0x7e {
				return j + 1
			}
			if s[j] < 0x20 || s[j] > 0x7e { // malformed: stop here
				return j
			}
		}
		return len(s)
	case ']', 'P', 'X', '^', '_':
		for j := i + 2; j < len(s); j++ {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
		}
		return len(s)
	}
	// ESC, intermediates (charset selection: ESC ( B), a final byte.
	j := i + 1
	for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
		j++
	}
	return min(j+1, len(s))
}

// squeeze drops trailing spaces and tabs, turns CRLF into LF and folds
// runs of blank lines into one.
func squeeze(text string) string {
	if !strings.Contains(text, " \n") && !strings.Contains(text, "\t\n") && !strings.Contains(text, "\r\n") &&
		!strings.Contains(text, "\n\n\n") && !strings.HasSuffix(text, " ") && !strings.HasSuffix(text, "\t") {
		return text
	}
	out := make([]byte, 0, len(text))
	newlines := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '\r' && i+1 < len(text) && text[i+1] == '\n':
		case c == '\n':
			out = trimSpaceRight(out)
			if newlines++; newlines <= 2 {
				out = append(out, '\n')
			}
		default:
			if c != ' ' && c != '\t' {
				newlines = 0
			}
			out = append(out, c)
		}
	}
	return view(trimSpaceRight(out))
}

// view returns b as a string without copying; b is never written again.
func view(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

func trimSpaceRight(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	return b
}

// truncate keeps the first head and last tail bytes, cut at line ends
// where one is near and never inside a UTF-8 character, with a note on
// what was left out.
func truncate(text string, head, tail int) string {
	h := head
	if nl := strings.LastIndexByte(text[head*4/5:head], '\n'); nl >= 0 {
		h = head*4/5 + nl + 1
	}
	for h > 0 && !utf8.RuneStart(text[h]) {
		h--
	}
	t := len(text) - tail
	if nl := strings.IndexByte(text[t:t+tail/5], '\n'); nl >= 0 {
		t += nl + 1
	}
	for t < len(text) && !utf8.RuneStart(text[t]) {
		t++
	}
	if t <= h {
		return text
	}
	note := "[… " + strconv.Itoa(t-h) + " bytes of output omitted by PromptGate …]\n"
	if h > 0 && text[h-1] != '\n' {
		note = "\n" + note
	}
	out := text[:h] + note + text[t:]
	if len(out) >= len(text) {
		return text
	}
	return out
}
