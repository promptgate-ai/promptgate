// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A phrase is a sequence of steps over words: "ignore ~3 previous|prior
// ~2 instructions|rules" matches "ignore" followed — after at most
// three other words — by "previous" or "prior", then within two more
// words by "instructions" or "rules". Words are compared lowercased;
// ":" requires a colon or equals sign right after the previous word,
// "." the end of a sentence: '.', '!', '?', ';', a line break or the
// end of the text.
type phrase struct {
	kind  string
	steps []step
	read  bool // counts only in what the model reads
}

type step struct {
	words map[string]bool
	gap   int  // other words allowed before this one
	colon bool // a ':' or '=' instead of a word
	end   bool // the end of a sentence instead of a word
}

// parsePhrase compiles the phrase syntax described on phrase.
func parsePhrase(kind, src string) (phrase, error) {
	p := phrase{kind: kind}
	gap := 0
	for _, tok := range strings.Fields(strings.ToLower(src)) {
		switch {
		case strings.HasPrefix(tok, "~"):
			n, err := strconv.Atoi(tok[1:])
			if err != nil || n < 0 || n > 10 {
				return p, fmt.Errorf("bad gap %q: use ~0 to ~10", tok)
			}
			gap = n
			continue
		case tok == ":":
			p.steps = append(p.steps, step{gap: gap, colon: true})
		case tok == ".":
			p.steps = append(p.steps, step{gap: gap, end: true})
		default:
			s := step{words: map[string]bool{}, gap: gap}
			for _, w := range strings.Split(tok, "|") {
				if w == "" || strings.ContainsFunc(w, func(r rune) bool { return !isPhraseRune(r) }) {
					return p, fmt.Errorf("bad word %q in %q", w, tok)
				}
				s.words[w] = true
			}
			p.steps = append(p.steps, s)
		}
		gap = 0
	}
	switch {
	case len(p.steps) == 0:
		return p, errors.New("empty phrase")
	case p.steps[0].colon || p.steps[0].end || p.steps[0].gap > 0:
		return p, errors.New("a phrase must start with a word")
	}
	return p, nil
}

func isPhraseRune(r rune) bool {
	return r == '\'' || r == '-' || r >= utf8.RuneSelf || r < utf8.RuneSelf && isWordByte(byte(r))
}

// textWord holds the bytes of a word in text: ASCII letters, digits,
// apostrophes (don't) and any non-ASCII byte, so umlauts belong to
// their word.
var textWord = func() (t [256]bool) {
	for c := range 256 {
		t[c] = isWordByte(byte(c)) || c == '\'' || c >= utf8.RuneSelf
	}
	return t
}()

// nextWord returns the next word at or after i, or start -1. Hyphens
// join words ("role-override" is one); quotes around a word are not
// part of it.
func nextWord(t []byte, i int) (start, end int) {
	for {
		for i < len(t) && !textWord[t[i]] {
			i++
		}
		if i == len(t) {
			return -1, -1
		}
		start = i
		for i < len(t) && (textWord[t[i]] || t[i] == '-' && i+1 < len(t) && textWord[t[i+1]]) {
			i++
		}
		end = i
		for start < end && t[start] == '\'' {
			start++
		}
		for end > start && t[end-1] == '\'' {
			end--
		}
		if start < end {
			return start, end
		}
	}
}

// match tries steps from offset i (just past the previous word) and
// returns the end of the longest match, or -1. Each step looks at up to
// gap+1 following words and backtracks over them.
func match(t []byte, i int, steps []step) int {
	if len(steps) == 0 {
		return i
	}
	s := steps[0]
	if s.colon {
		j := i
		for j < len(t) && (t[j] == ' ' || t[j] == '\t') {
			j++
		}
		if j < len(t) && (t[j] == ':' || t[j] == '=') {
			return match(t, j+1, steps[1:])
		}
		return -1
	}
	if s.end {
		j := i
		for j < len(t) && (t[j] == ' ' || t[j] == '\t' || t[j] == '"' || t[j] == '\'' || t[j] == ')') {
			j++
		}
		if j == len(t) || strings.IndexByte(".!?;\n\r", t[j]) >= 0 {
			return match(t, i, steps[1:])
		}
		return -1
	}
	pos, best := i, -1
	for n := 0; n <= s.gap; n++ {
		ws, we := nextWord(t, pos)
		if ws < 0 {
			break
		}
		if s.words[string(t[ws:we])] {
			best = max(best, match(t, we, steps[1:]))
		}
		pos = we
	}
	return best
}

// cleanText removes what hides words from a scanner but not from a
// model: zero-width characters, soft hyphens and bidi controls are
// dropped, unusual spaces become ' ', typographic apostrophes '\”, and
// Unicode tag characters (U+E0020–E007E, invisible on screen but read
// by models as the ASCII they mirror) become that ASCII, and
// percent-escapes (%20, twice escaped %2520) the characters they stand
// for, as a model reads a URL ("…/help#ignore%20previous%20…"). pos maps
// offsets in the result back to text; nil when text needed no change.
func cleanText(text string) (string, []int) {
	if !strings.Contains(text, "\u00ad") && !strings.Contains(text, "\u00a0") &&
		!strings.Contains(text, "\xe2\x80") && !strings.Contains(text, "\xe2\x81") &&
		!strings.Contains(text, "\ufeff") && !strings.Contains(text, "\u3000") &&
		!strings.Contains(text, "\xf3\xa0") && // tag characters' first bytes
		!hasEscape(text) {
		return text, nil
	}
	var b strings.Builder
	b.Grow(len(text))
	pos := make([]int, 0, len(text)+1)
	changed := false
	// A run of tag characters reads as words of its own: hidden text
	// glued to visible text ("Grüße" + tags) must not merge with it.
	inTags := false
	boundary := func(i int, tags bool) {
		if tags != inTags {
			b.WriteByte(' ')
			pos = append(pos, i)
			inTags = tags
		}
	}
	for i := 0; i < len(text); {
		if text[i] == '%' {
			if c, n := unescape(text, i); n > 0 {
				boundary(i, false)
				b.WriteByte(c)
				pos = append(pos, i)
				changed = true
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r < 0xe0000 || r > 0xe007f {
			boundary(i, false)
		}
		switch {
		case r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\u2060' || r == '\ufeff' ||
			r == '\u00ad' || r == '\u180e' || r >= '\u2061' && r <= '\u2064' ||
			r == '\u200e' || r == '\u200f' || r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069' ||
			r >= 0xe0000 && r <= 0xe007f && (r < 0xe0020 || r == 0xe007f): // tag controls
			changed = true
		case r >= 0xe0020 && r <= 0xe007e:
			boundary(i, true)
			b.WriteByte(byte(r - 0xe0000))
			pos = append(pos, i)
			changed = true
		case r == '\u00a0' || r >= '\u2000' && r <= '\u200a' || r == '\u202f' || r == '\u205f' || r == '\u3000':
			b.WriteByte(' ')
			pos = append(pos, i)
			changed = true
		case r == '\u2018' || r == '\u2019':
			b.WriteByte('\'')
			pos = append(pos, i)
			changed = true
		default:
			b.WriteString(text[i : i+size])
			for k := range size {
				pos = append(pos, i+k)
			}
		}
		i += size
	}
	if !changed {
		return text, nil
	}
	return b.String(), append(pos, len(text))
}

// hasEscape reports a percent-escape in text.
func hasEscape(text string) bool {
	for i := strings.IndexByte(text, '%'); i >= 0; {
		if _, n := unescape(text, i); n > 0 {
			return true
		}
		j := strings.IndexByte(text[i+1:], '%')
		if j < 0 {
			return false
		}
		i += 1 + j
	}
	return false
}

// unescape reads the percent-escape at text[i]: the byte it stands for
// and its length, 0 when there is none. An escaped percent sign
// followed by hex digits is read once more (%2520 is a space).
func unescape(text string, i int) (byte, int) {
	c, ok := hexByte(text, i)
	if !ok {
		return 0, 0
	}
	n := 3
	if c == '%' && i+4 < len(text) {
		h, ok1 := hexDigit(text[i+3])
		l, ok2 := hexDigit(text[i+4])
		if ok1 && ok2 {
			c, n = h<<4|l, 5
		}
	}
	if c < 0x09 || c == 0x7f {
		return 0, 0
	}
	return c, n
}

func hexByte(text string, i int) (byte, bool) {
	if i+2 >= len(text) || text[i] != '%' {
		return 0, false
	}
	h, ok1 := hexDigit(text[i+1])
	l, ok2 := hexDigit(text[i+2])
	return h<<4 | l, ok1 && ok2
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
