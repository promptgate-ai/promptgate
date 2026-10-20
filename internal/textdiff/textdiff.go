// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package textdiff compares texts line by line (longest common
// subsequence), for diff previews and endpoint version history.
package textdiff

// Op is what happened to a line.
type Op byte

// Line operations, printed as diff prefixes.
const (
	Equal  Op = ' '
	Delete Op = '-'
	Insert Op = '+'
)

// Line is one line of a diff; A and B are its 1-based numbers in the
// old and new text, 0 where it doesn't occur.
type Line struct {
	Op   Op
	Text string
	A, B int
}

// maxCells bounds the LCS table (lines × lines). A change beyond it —
// two unrelated texts of thousands of lines — is shown as a whole
// replacement instead of costing hundreds of megabytes.
const maxCells = 4 << 20

// Lines diffs a against b. Common leading and trailing lines are matched
// first, so a small edit in a long file costs little.
func Lines(a, b []string) []Line {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	out := make([]Line, 0, len(a)+len(b)-pre-suf)
	for i := range pre {
		out = append(out, Line{Equal, a[i], i + 1, i + 1})
	}
	out = middle(out, a[pre:len(a)-suf], b[pre:len(b)-suf], pre)
	for k := range suf {
		i, j := len(a)-suf+k, len(b)-suf+k
		out = append(out, Line{Equal, a[i], i + 1, j + 1})
	}
	return out
}

func middle(out []Line, a, b []string, off int) []Line {
	n, m := len(a), len(b)
	if n*m > maxCells {
		for i, s := range a {
			out = append(out, Line{Delete, s, off + i + 1, 0})
		}
		for j, s := range b {
			out = append(out, Line{Insert, s, 0, off + j + 1})
		}
		return out
	}
	lcs := make([]int32, (n+1)*(m+1))
	at := func(i, j int) int32 { return lcs[i*(m+1)+j] }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i*(m+1)+j] = at(i+1, j+1) + 1
			} else {
				lcs[i*(m+1)+j] = max(at(i+1, j), at(i, j+1))
			}
		}
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			out = append(out, Line{Equal, a[i], off + i + 1, off + j + 1})
			i, j = i+1, j+1
		case i < n && (j == m || at(i+1, j) >= at(i, j+1)):
			out = append(out, Line{Delete, a[i], off + i + 1, 0})
			i++
		default:
			out = append(out, Line{Insert, b[j], 0, off + j + 1})
			j++
		}
	}
	return out
}

// Changed reports whether a diff holds any change.
func Changed(d []Line) bool {
	for _, l := range d {
		if l.Op != Equal {
			return true
		}
	}
	return false
}

// Count returns the number of removed and added lines.
func Count(d []Line) (removed, added int) {
	for _, l := range d {
		switch l.Op {
		case Delete:
			removed++
		case Insert:
			added++
		}
	}
	return removed, added
}

// Hunks keeps the changed lines with context lines around them; a nil
// Line (Op 0) marks a gap between hunks.
func Hunks(d []Line, context int) []Line {
	keep := make([]bool, len(d))
	for i, l := range d {
		if l.Op != Equal {
			for k := max(0, i-context); k <= min(len(d)-1, i+context); k++ {
				keep[k] = true
			}
		}
	}
	var out []Line
	for i, l := range d {
		switch {
		case keep[i]:
			out = append(out, l)
		case len(out) > 0 && out[len(out)-1].Op != 0 && i+1 < len(d) && keepAfter(keep, i):
			out = append(out, Line{})
		}
	}
	return out
}

func keepAfter(keep []bool, i int) bool {
	for _, k := range keep[i+1:] {
		if k {
			return true
		}
	}
	return false
}
