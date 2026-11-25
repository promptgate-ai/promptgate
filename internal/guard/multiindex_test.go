// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The index finds exactly what a word-by-word search finds, overlaps
// and words inside other words included.
func TestMultiIndexMatchesNaiveSearch(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	word := func(alphabet string, n int) string {
		var b strings.Builder
		for range n {
			b.WriteByte(alphabet[r.IntN(len(alphabet))])
		}
		return b.String()
	}
	for round := range 200 {
		alphabet := "abcab-ä"[:3+round%5]
		words := make([]string, 1+r.IntN(40))
		for i := range words {
			words[i] = word(alphabet, 1+r.IntN(5))
		}
		text := word(alphabet+"xyz ", 300)
		m := NewMultiIndex(words)
		var got []string
		m.Find([]byte(text), func(id, end int) { got = append(got, text[end-len(words[id]):end]+"@"+strconv.Itoa(end)) })
		var want []string
		for end := 1; end <= len(text); end++ {
			for _, w := range words {
				if strings.HasSuffix(text[:end], w) {
					want = append(want, w+"@"+strconv.Itoa(end))
				}
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("round %d, words %q:\ngot  %v\nwant %v", round, words, got, want)
		}
	}
}
