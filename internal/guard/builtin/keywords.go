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
// Words are found in one pass over the case-folded text (Aho-Corasick),
// so a list of thousands costs about as much as a short one; a regexp
// (?i) alternation is the fallback for the rare text that can't be
// folded in place, compiled when first needed.
type keywords struct {
	Words         []string `yaml:"words"`
	WholeWords    *bool    `yaml:"whole_words"`
	CaseSensitive bool     `yaml:"case_sensitive"`

	words  []string // searched form
	index  *guard.MultiIndex
	quoted []string
	re     func() *regexp.Regexp
	whole  bool
	bufs   sync.Pool
}

func newKeywords(settings map[string]any) (any, error) {
	k := &keywords{bufs: sync.Pool{New: func() any { return new([]byte) }}}
	if err := guard.Decode(settings, k); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, w := range k.Words {
		if w = strings.TrimSpace(w); w != "" {
			if !k.CaseSensitive {
				w = strings.ToLower(w)
			}
			if !seen[w] { // lists often repeat entries
				seen[w] = true
				k.words = append(k.words, w)
				k.quoted = append(k.quoted, regexp.QuoteMeta(w))
			}
		}
	}
	if len(k.words) == 0 {
		return nil, errors.New("words must list at least one word or phrase")
	}
	k.index = guard.NewMultiIndex(k.words)
	k.re = sync.OnceValue(func() *regexp.Regexp {
		// Longest first: the leftmost alternative wins, and "credit card"
		// must beat "credit".
		sort.SliceStable(k.quoted, func(i, j int) bool { return len(k.quoted[i]) > len(k.quoted[j]) })
		return regexp.MustCompile("(?i)(?:" + strings.Join(k.quoted, "|") + ")") // quoted literals always compile
	})
	k.whole = k.WholeWords == nil || *k.WholeWords
	return k, nil
}

func (k *keywords) Detect(text string, emit func(guard.Match)) {
	haystack := unsafe.Slice(unsafe.StringData(text), len(text)) // read only
	if !k.CaseSensitive {
		bp := k.bufs.Get().(*[]byte)
		defer k.bufs.Put(bp)
		folded, ok := guard.Fold(text, *bp)
		*bp = folded
		if !ok {
			k.detectRegexp(text, emit)
			return
		}
		haystack = folded
	}
	var ms []guard.Match
	k.index.Find(haystack, func(id, end int) {
		start := end - len(k.words[id])
		if k.whole && !(boundary(text, start, true) && boundary(text, end, false)) {
			return
		}
		ms = append(ms, guard.Match{Kind: "keyword", Start: start, End: end})
	})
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
	for _, loc := range k.re().FindAllStringIndex(text, -1) {
		if k.whole && !(boundary(text, loc[0], true) && boundary(text, loc[1], false)) {
			continue
		}
		emit(guard.Match{Kind: "keyword", Start: loc[0], End: loc[1]})
	}
}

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
