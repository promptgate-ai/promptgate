// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

// MultiIndex finds which of many literal words occur in a text in one
// pass (Aho-Corasick). Detectors use it as a prefilter: only the rules
// whose keywords appear run their regular expressions.
type MultiIndex struct {
	next [][256]int32 // goto + failure, flattened into a DFA
	out  [][]int      // word ids ending at each state
	n    int          // words
}

// NewMultiIndex builds an index; words should be lowercase when texts
// are searched folded.
func NewMultiIndex(words []string) *MultiIndex {
	m := &MultiIndex{next: make([][256]int32, 1), out: make([][]int, 1), n: len(words)}
	for id, w := range words {
		s := int32(0)
		for i := 0; i < len(w); i++ {
			c := w[i]
			if m.next[s][c] == 0 {
				m.next = append(m.next, [256]int32{})
				m.out = append(m.out, nil)
				m.next[s][c] = int32(len(m.next) - 1)
			}
			s = m.next[s][c]
		}
		if len(w) > 0 {
			m.out[s] = append(m.out[s], id)
		}
	}
	// Breadth-first: complete the transitions with failure links.
	fail := make([]int32, len(m.next))
	var queue []int32
	for c := 0; c < 256; c++ {
		if s := m.next[0][c]; s != 0 {
			queue = append(queue, s)
		}
	}
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		m.out[r] = append(m.out[r], m.out[fail[r]]...)
		for c := 0; c < 256; c++ {
			s := m.next[r][c]
			if s == 0 {
				m.next[r][c] = m.next[fail[r]][c]
				continue
			}
			fail[s] = m.next[fail[r]][c]
			queue = append(queue, s)
		}
	}
	return m
}

// Find calls fn for every occurrence: the word's id and the offset
// just past it.
func (m *MultiIndex) Find(text []byte, fn func(id, end int)) {
	s := int32(0)
	for i, c := range text {
		s = m.next[s][c]
		for _, id := range m.out[s] {
			fn(id, i+1)
		}
	}
}

// Len is the number of words.
func (m *MultiIndex) Len() int { return m.n }
