// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package textdiff

import (
	"fmt"
	"strings"
	"testing"
)

func render(d []Line) string {
	var b strings.Builder
	for _, l := range d {
		if l.Op == 0 {
			b.WriteString("…|")
			continue
		}
		fmt.Fprintf(&b, "%c%s:%d:%d|", l.Op, l.Text, l.A, l.B)
	}
	return b.String()
}

func TestLines(t *testing.T) {
	got := render(Lines([]string{"a", "b", "c"}, []string{"a", "x", "c", "d"}))
	if want := " a:1:1|-b:2:0|+x:0:2| c:3:3|+d:0:4|"; got != want {
		t.Errorf("got %s want %s", got, want)
	}
	if d := Lines(nil, nil); len(d) != 0 || Changed(d) {
		t.Error("empty")
	}
	d := Lines([]string{"a"}, []string{"a"})
	if Changed(d) {
		t.Error("equal texts")
	}
	if r, a := Count(Lines([]string{"a", "b"}, []string{"c"})); r != 2 || a != 1 {
		t.Errorf("count %d %d", r, a)
	}
}

func TestLinesBoundsMemory(t *testing.T) {
	a, b := make([]string, 3000), make([]string, 3000)
	for i := range a {
		a[i], b[i] = fmt.Sprint("a", i), fmt.Sprint("b", i)
	}
	d := Lines(a, b) // 9M cells: replaced whole
	if r, ad := Count(d); r != 3000 || ad != 3000 || d[0].Op != Delete {
		t.Errorf("%d %d", r, ad)
	}
	// A small change inside a long file is cheap: prefix and suffix match.
	long := make([]string, 50000)
	for i := range long {
		long[i] = fmt.Sprint(i)
	}
	edited := append([]string(nil), long...)
	edited[25000] = "changed"
	if r, ad := Count(Lines(long, edited)); r != 1 || ad != 1 {
		t.Errorf("one line: %d %d", r, ad)
	}
}

func TestHunks(t *testing.T) {
	a := strings.Split("1 2 3 4 5 6 7 8 9 10", " ")
	b := strings.Split("1 2 x 4 5 6 7 8 9 y", " ")
	got := render(Hunks(Lines(a, b), 1))
	if want := " 2:2:2|-3:3:0|+x:0:3| 4:4:4|…| 9:9:9|-10:10:0|+y:0:10|"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if h := Hunks(Lines(a, a), 3); len(h) != 0 {
		t.Errorf("no change, no hunks: %v", h)
	}
}
