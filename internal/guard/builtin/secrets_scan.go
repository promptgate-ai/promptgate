// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"sort"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// scratch is per-call working memory, pooled.
type scratch struct {
	folded []byte
	full   []bool     // rule runs over the whole text
	wins   [][]window // windows an anchored rule runs in
}

// window is a byte range of the text one rule searches.
type window struct{ start, end int }

// windowPad is the reach assumed for rules without a bounded one.
const windowPad = 512

func (s *secrets) Detect(text string, emit func(guard.Match)) {
	sc := s.bufs.Get().(*scratch)
	defer s.bufs.Put(sc)
	folded, ok := guard.Fold(text, sc.folded)
	if ok {
		sc.folded = folded
	} else { // keyword offsets would drift; search whole texts instead
		folded = []byte(strings.ToLower(text))
	}
	sc.full = resetBools(sc.full, len(s.rules))
	if cap(sc.wins) < len(s.rules) {
		sc.wins = make([][]window, len(s.rules))
	}
	sc.wins = sc.wins[:len(s.rules)]
	for ri, r := range s.rules {
		sc.wins[ri] = sc.wins[ri][:0]
		sc.full[ri] = len(r.keywords) == 0
	}
	s.index.Find(folded, func(id, end int) {
		start := end - s.wordLen[id]
		for _, ri := range s.byWord[id] {
			switch {
			case sc.full[ri]:
			case !s.rules[ri].anchored || !ok:
				sc.full[ri] = true
			default:
				sc.wins[ri] = addWindow(sc.wins[ri], text, start, end, s.rules[ri].reach)
			}
		}
	})
	var found []guard.Match
	deadline := time.Now().Add(scanBudget(len(text)))
	for ri, r := range s.rules {
		if (sc.full[ri] || len(sc.wins[ri]) > 0) && time.Now().After(deadline) {
			// Text crafted to wake every rule could otherwise hold a
			// CPU for seconds. Stopping is reported, never silent: with
			// action block the request is refused.
			found = append(found, guard.Match{Kind: "incomplete_scan"})
			break
		}
		if sc.full[ri] || covered(sc.wins[ri]) > len(text)/2 {
			found = r.find(text, 0, len(text), s.global, found)
			continue
		}
		for _, w := range sc.wins[ri] {
			found = r.find(text, w.start, w.end, s.global, found)
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Start < found[j].Start })
	for _, m := range found {
		emit(m)
	}
}

// scanBudget bounds the time spent on one text: 50 ms plus 0.25 ms per
// KiB — about 100 ms for 200 KiB, where real source code needs ~5 ms.
var scanBudget = func(n int) time.Duration {
	return 50*time.Millisecond + time.Duration(n)*time.Millisecond/4096
}

// addWindow adds the window around a keyword at text[start:end] —
// as far as a match can reach — merging it into the previous one when
// they touch (occurrences arrive in text order).
//
// The edges are moved to where the window behaves like the whole text:
// the start just after a non-word byte, so \b means the same, and the
// end just before whitespace, where the original would have matched
// the rules' closing [\s…] instead of their $.
func addWindow(ws []window, text string, start, end, reach int) []window {
	if reach <= 0 {
		reach = windowPad
	}
	lo, hi := max(0, start-reach), min(len(text), end+reach)
	for lo > 0 && isWordByte(text[lo-1]) {
		lo--
	}
	if i := strings.IndexAny(text[hi:], " \t\r\n"); i >= 0 {
		hi += i
	} else {
		hi = len(text)
	}
	if n := len(ws); n > 0 && lo <= ws[n-1].end {
		ws[n-1].end = max(ws[n-1].end, hi)
		return ws
	}
	return append(ws, window{lo, hi})
}

func covered(ws []window) int {
	n := 0
	for _, w := range ws {
		n += w.end - w.start
	}
	return n
}

func resetBools(b []bool, n int) []bool {
	if cap(b) < n {
		return make([]bool, n)
	}
	b = b[:n]
	clear(b)
	return b
}

// find appends the rule's findings in text[lo:hi] that don't overlap
// earlier ones — rules run in priority order, so the first rule to
// claim a span wins.
func (r secretRule) find(text string, lo, hi int, global secretAllow, found []guard.Match) []guard.Match {
	for _, loc := range r.re.FindAllStringSubmatchIndex(text[lo:hi], -1) {
		for i := range loc {
			if loc[i] >= 0 {
				loc[i] += lo
			}
		}
		if r.wordStart && loc[0] > 0 && isWordByte(text[loc[0]-1]) {
			continue
		}
		start, end := secretSpan(loc, r.group)
		secret := text[start:end]
		switch {
		case r.reject != nil && r.reject(secret),
			r.entropy > 0 && entropy(secret) < r.entropy,
			overlaps(found, start, end):
			continue
		}
		line := lineOf(text, loc[0], loc[1])
		if global.allows(secret, text[loc[0]:loc[1]], line) || r.allowed(secret, text[loc[0]:loc[1]], line) {
			continue
		}
		found = append(found, guard.Match{Kind: r.kind, Start: start, End: end})
	}
	return found
}

func isWordByte(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
