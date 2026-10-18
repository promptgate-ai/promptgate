// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// keywords finds listed words or phrases. Matching ignores case unless
// case_sensitive is set, and by default only whole words count, so
// "ass" doesn't flag "class". Which word matched is never reported.
//
// Words are found by literal search in the case-folded text; a regexp
// (?i) alternation is the fallback for the rare text that can't be
// folded in place.
type keywords struct {
	Words         []string `yaml:"words"`
	WholeWords    *bool    `yaml:"whole_words"`
	CaseSensitive bool     `yaml:"case_sensitive"`

	words []string // searched form, longest first
	re    *regexp.Regexp
	whole bool
	bufs  sync.Pool
}

func newKeywords(settings map[string]any) (any, error) {
	k := &keywords{bufs: sync.Pool{New: func() any { return new([]byte) }}}
	if err := guard.Decode(settings, k); err != nil {
		return nil, err
	}
	var quoted []string
	for _, w := range k.Words {
		if w = strings.TrimSpace(w); w != "" {
			if !k.CaseSensitive {
				w = strings.ToLower(w)
			}
			k.words = append(k.words, w)
			quoted = append(quoted, regexp.QuoteMeta(w))
		}
	}
	if len(k.words) == 0 {
		return nil, errors.New("words must list at least one word or phrase")
	}
	// Longest first, so "credit card" wins over "credit".
	sort.SliceStable(k.words, func(i, j int) bool { return len(k.words[i]) > len(k.words[j]) })
	k.re = regexp.MustCompile("(?i)(?:" + strings.Join(quoted, "|") + ")") // quoted literals always compile
	k.whole = k.WholeWords == nil || *k.WholeWords
	return k, nil
}

func (k *keywords) Detect(text string, emit func(guard.Match)) {
	haystack := text
	if !k.CaseSensitive {
		bp := k.bufs.Get().(*[]byte)
		defer k.bufs.Put(bp)
		folded, ok := guard.Fold(text, *bp)
		*bp = folded
		if !ok {
			k.detectRegexp(text, emit)
			return
		}
		haystack = unsafeString(folded)
	}
	var ms []guard.Match
	for _, w := range k.words {
		for off := 0; ; {
			i := strings.Index(haystack[off:], w)
			if i < 0 {
				break
			}
			start, end := off+i, off+i+len(w)
			off = start + 1
			if k.whole && !(boundary(text, start, true) && boundary(text, end, false)) {
				continue
			}
			ms = append(ms, guard.Match{Kind: "keyword", Start: start, End: end})
		}
	}
	// Leftmost first, longer before shorter; drop overlaps.
	sort.SliceStable(ms, func(i, j int) bool {
		if ms[i].Start != ms[j].Start {
			return ms[i].Start < ms[j].Start
		}
		return ms[i].End > ms[j].End
	})
	last := 0
	for _, m := range ms {
		if m.Start >= last {
			emit(m)
			last = m.End
		}
	}
}

func (k *keywords) detectRegexp(text string, emit func(guard.Match)) {
	for _, loc := range k.re.FindAllStringIndex(text, -1) {
		if k.whole && !(boundary(text, loc[0], true) && boundary(text, loc[1], false)) {
			continue
		}
		emit(guard.Match{Kind: "keyword", Start: loc[0], End: loc[1]})
	}
}

// unsafeString views b as a string without copying; b must not change
// while the string is in use.
func unsafeString(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

// boundary reports whether a word ends at offset i: the neighbouring
// rune (before i for a start, at i for an end) is not a letter or digit.
func boundary(s string, i int, start bool) bool {
	var r rune
	if start {
		if i == 0 {
			return true
		}
		r, _ = utf8.DecodeLastRuneInString(s[:i])
	} else {
		if i == len(s) {
			return true
		}
		r, _ = utf8.DecodeRuneInString(s[i:])
	}
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
}
