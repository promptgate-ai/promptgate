// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

// MultiIndex finds which of many literal words occur in a text in one
// pass (Aho-Corasick). Detectors use it as a prefilter: only the rules
// whose keywords appear run their regular expressions.
//
// The automaton is a DFA over byte classes: bytes that occur in no word
// share class 0, so a state's row has one column per distinct word byte
// instead of 256 — small enough to stay in cache.
//
// States are stored premultiplied by the row width, and those where
// words end are numbered last, so a step costs one addition and one
// load, and "did a word end here" one comparison.
type MultiIndex struct {
	class   [256]uint8
	nc      int     // classes
	next    []int32 // state + class → state (states premultiplied by nc)
	out     [][]int // word ids ending at each state, by state/nc
	outFrom int32   // first state with words
	n       int     // words
}

// NewMultiIndex builds an index; words should be lowercase when texts
// are searched folded.
func NewMultiIndex(words []string) *MultiIndex {
	m := &MultiIndex{n: len(words), nc: 1}
	for _, w := range words {
		for i := 0; i < len(w); i++ {
			if m.class[w[i]] == 0 {
				m.class[w[i]] = uint8(m.nc)
				m.nc++
			}
		}
	}
	// A trie with 256-wide rows first; compressed below.
	trie := make([][256]int32, 1)
	m.out = make([][]int, 1)
	for id, w := range words {
		s := int32(0)
		for i := 0; i < len(w); i++ {
			c := w[i]
			if trie[s][c] == 0 {
				trie = append(trie, [256]int32{})
				m.out = append(m.out, nil)
				trie[s][c] = int32(len(trie) - 1)
			}
			s = trie[s][c]
		}
		if len(w) > 0 {
			m.out[s] = append(m.out[s], id)
		}
	}
	// Breadth-first: complete the transitions with failure links.
	fail := make([]int32, len(trie))
	var queue []int32
	for c := 0; c < 256; c++ {
		if s := trie[0][c]; s != 0 {
			queue = append(queue, s)
		}
	}
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		m.out[r] = append(m.out[r], m.out[fail[r]]...)
		for c := 0; c < 256; c++ {
			s := trie[r][c]
			if s == 0 {
				trie[r][c] = trie[fail[r]][c]
				continue
			}
			fail[s] = trie[fail[r]][c]
			queue = append(queue, s)
		}
	}
	// Renumber: states without words first (the root stays 0).
	order := make([]int32, 0, len(trie))
	for st := range trie {
		if len(m.out[st]) == 0 {
			order = append(order, int32(st))
		}
	}
	m.outFrom = int32(len(order) * m.nc)
	for st := range trie {
		if len(m.out[st]) > 0 {
			order = append(order, int32(st))
		}
	}
	id := make([]int32, len(trie))
	for n, st := range order {
		id[st] = int32(n * m.nc)
	}
	// Every byte of a class leads to the same state, so one column per
	// class keeps the whole DFA.
	m.next = make([]int32, len(trie)*m.nc)
	out := make([][]int, len(trie))
	for st := range trie {
		row := id[st]
		out[row/int32(m.nc)] = m.out[st]
		for c := 0; c < 256; c++ {
			m.next[row+int32(m.class[c])] = id[trie[st][c]]
		}
	}
	m.out = out
	return m
}

// Find calls fn for every occurrence: the word's id and the offset
// just past it.
func (m *MultiIndex) Find(text []byte, fn func(id, end int)) {
	s := int32(0)
	for i, c := range text {
		s = m.next[s+int32(m.class[c])]
		if s >= m.outFrom {
			for _, id := range m.out[s/int32(m.nc)] {
				fn(id, i+1)
			}
		}
	}
}

// Len is the number of words.
func (m *MultiIndex) Len() int { return m.n }
