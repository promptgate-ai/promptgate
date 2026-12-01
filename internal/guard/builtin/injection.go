// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// injection finds prompt injection: instructions to ignore previous
// ones, to reveal the system prompt, to assume a role without rules,
// and chat-template control tokens. Phrases are matched word by word
// from their first word (see wordIndex); zero-width characters and
// unusual spaces are removed first, so they can't split a word.
type injection struct {
	Kinds     []string          `yaml:"kinds"`     // only these kinds; default all
	Languages []string          `yaml:"languages"` // built-in phrase sets; default all
	Custom    []customInjection `yaml:"custom"`

	phrases []phrase
	index   *wordIndex // phrases that count in typed text
	readIdx *wordIndex // all of them, for what the model reads
	tokens  []string   // chat-template tokens, when detected
	regexps []piiPattern
	mdExfil bool // markdown images carrying data, in what the model reads
	bufs    sync.Pool
}

type customInjection struct {
	Kind    string `yaml:"kind"`
	Phrase  string `yaml:"phrase"`  // phrase syntax: "ignoriere ~3 alle ~2 anweisungen"
	Pattern string `yaml:"pattern"` // or a regular expression
}

func newInjection(settings map[string]any) (any, error) {
	in := &injection{bufs: sync.Pool{New: func() any { return new([]byte) }}}
	if err := guard.Decode(settings, in); err != nil {
		return nil, err
	}
	kinds := map[string]bool{}
	for _, k := range in.Kinds {
		if !slices.Contains(injectionKinds, k) {
			return nil, fmt.Errorf("unknown injection kind %q (available: %s)", k, strings.Join(injectionKinds, ", "))
		}
		kinds[k] = true
	}
	on := func(k string) bool { return in.Kinds == nil || kinds[k] }
	langs := in.Languages
	if langs == nil {
		langs = []string{"en", "de"}
	}
	for _, l := range langs {
		set, ok := injectionPhrases[l]
		if !ok {
			return nil, fmt.Errorf("unknown language %q (available: de, en)", l)
		}
		for _, r := range append(set, readPhrases[l]...) {
			if on(r.kind) {
				p, err := parsePhrase(r.kind, r.src)
				if err != nil {
					panic(fmt.Sprintf("built-in phrase %q: %v", r.src, err))
				}
				p.read = readKinds[r.kind]
				in.phrases = append(in.phrases, p)
			}
		}
	}
	in.mdExfil = on(injMarkdown)
	if err := in.addCustom(); err != nil {
		return nil, err
	}
	if on(injTemplate) {
		in.tokens = templateTokens
	}
	if len(in.phrases) == 0 && len(in.tokens) == 0 && len(in.regexps) == 0 && !in.mdExfil {
		return nil, errors.New("no injection kinds left to detect")
	}
	in.index, in.readIdx = newWordIndex(in.phrases, false), newWordIndex(in.phrases, true)
	return in, nil
}

func (in *injection) addCustom() error {
	for i, c := range in.Custom {
		switch {
		case c.Kind == "" || (c.Phrase == "") == (c.Pattern == ""):
			return fmt.Errorf("custom[%d]: kind and either phrase or pattern are required", i)
		case c.Phrase != "":
			p, err := parsePhrase(c.Kind, c.Phrase)
			if err != nil {
				return fmt.Errorf("custom[%d]: %w", i, err)
			}
			in.phrases = append(in.phrases, p)
		default:
			re, err := compilePattern(c.Pattern)
			if err != nil {
				return fmt.Errorf("custom[%d]: %w", i, err)
			}
			in.regexps = append(in.regexps, piiPattern{c.Kind, re})
		}
	}
	return nil
}

// Detect reads text as a person's: the kinds that count only in what
// the model reads stay quiet.
func (in *injection) Detect(text string, emit func(guard.Match)) { in.DetectRead(text, false, emit) }

// DetectRead reads text; read says the model reads it (a tool's result,
// an attachment) rather than a person having typed it. There a finding
// covers the instruction around the phrase (see widen), so a mask
// leaves none of it.
func (in *injection) DetectRead(text string, read bool, emit func(guard.Match)) {
	var found []guard.Match
	add := func(kind string, start, end int) {
		if !overlaps(found, start, end) {
			found = append(found, guard.Match{Kind: kind, Start: start, End: end})
		}
	}
	md := read && in.mdExfil
	if len(in.phrases) > 0 || len(in.tokens) > 0 || md {
		clean, pos := cleanText(text)
		if md && strings.Contains(clean, "![") { // cleaned: hidden in tag characters too
			for _, loc := range markdownExfil.FindAllStringIndex(clean, -1) {
				add(injMarkdown, loc[0], loc[1])
			}
		}
		bp := in.bufs.Get().(*[]byte)
		folded, ok := guard.Fold(clean, *bp)
		if !ok {
			folded = asciiLower(clean, folded[:0])
		}
		*bp = folded
		idx := in.index
		if read {
			idx = in.readIdx
		}
		idx.find(folded, func(start, end int, phrases []int) {
			for _, pi := range phrases {
				if m := match(folded, end, in.phrases[pi].steps[1:]); m >= 0 {
					add(in.phrases[pi].kind, start, m)
					return
				}
			}
		})
		findTokens(folded, in.tokens, func(start, end int) { add(injTemplate, start, end) })
		in.bufs.Put(bp)
		if pos != nil {
			for i := range found {
				found[i].Start, found[i].End = pos[found[i].Start], pos[found[i].End]
			}
		}
	}
	for _, c := range in.regexps {
		for _, loc := range c.re.FindAllStringIndex(text, -1) {
			if loc[1] > loc[0] {
				add(c.kind, loc[0], loc[1])
			}
		}
	}
	if read {
		for i := range found {
			found[i].Start, found[i].End = widen(text, found[i].Kind, found[i].Start, found[i].End)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Start < found[j].Start })
	for _, m := range found {
		emit(m)
	}
}

// asciiLower lowercases ASCII only, keeping offsets where Fold can't.
func asciiLower(s string, buf []byte) []byte {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf = append(buf, c)
	}
	return buf
}
