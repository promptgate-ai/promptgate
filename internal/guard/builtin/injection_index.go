// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import "bytes"

// wordIndex finds the phrases a word can start. Phrases begin with
// whole words, so the text is walked word by word and each word looked
// up by its first byte and length — a table read and, rarely, a short
// comparison — instead of feeding every byte through an automaton.
type wordIndex struct {
	slots [256 * maxTrigger]struct{ off, n uint16 }
	trigs []trigger
}

type trigger struct {
	word    string
	phrases []int
}

const maxTrigger = 32 // longer words start no phrase

// newWordIndex indexes phrases; the read-only ones only when read, so
// typed text isn't walked through phrases that don't count in it.
func newWordIndex(phrases []phrase, read bool) *wordIndex {
	byWord := map[string][]int{}
	var order []string
	for pi, p := range phrases {
		if p.read && !read {
			continue
		}
		for w := range p.steps[0].words {
			if _, ok := byWord[w]; !ok {
				order = append(order, w)
			}
			byWord[w] = append(byWord[w], pi)
		}
	}
	x := &wordIndex{}
	bySlot := map[int][]string{}
	for _, w := range order {
		if len(w) < maxTrigger {
			k := int(w[0])*maxTrigger + len(w)
			bySlot[k] = append(bySlot[k], w)
		}
	}
	for k, ws := range bySlot {
		x.slots[k].off, x.slots[k].n = uint16(len(x.trigs)), uint16(len(ws))
		for _, w := range ws {
			x.trigs = append(x.trigs, trigger{w, byWord[w]})
		}
	}
	return x
}

// find calls fn for each word of t that starts phrases. It splits words
// as nextWord does, inlined: this loop touches every byte of the text.
func (x *wordIndex) find(t []byte, fn func(start, end int, phrases []int)) {
	n := len(t)
	for i := 0; i < n; {
		for i < n && !textWord[t[i]] {
			i++
		}
		ws := i
		for i < n && textWord[t[i]] {
			i++
		}
		for i+1 < n && t[i] == '-' && textWord[t[i+1]] {
			for i++; i < n && textWord[t[i]]; i++ {
			}
		}
		we := i
		for ws < we && t[ws] == '\'' {
			ws++
		}
		for we > ws && t[we-1] == '\'' {
			we--
		}
		if we == ws || we-ws >= maxTrigger {
			continue
		}
		s := x.slots[int(t[ws])*maxTrigger+we-ws]
		for _, tr := range x.trigs[s.off : s.off+s.n] {
			if string(t[ws:we]) == tr.word {
				fn(ws, we, tr.phrases)
				break
			}
		}
	}
}

// findTokens calls fn for each chat-template token in t; all of them
// start with '<' or '['.
func findTokens(t []byte, tokens []string, fn func(start, end int)) {
	for _, open := range []byte{'<', '['} {
		for i := 0; ; {
			j := bytes.IndexByte(t[i:], open)
			if j < 0 {
				break
			}
			i += j
			for _, tok := range tokens {
				if bytes.HasPrefix(t[i:], []byte(tok)) {
					fn(i, i+len(tok))
					break
				}
			}
			i++
		}
	}
}
