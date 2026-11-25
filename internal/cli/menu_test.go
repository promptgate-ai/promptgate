// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestMenuKeys(t *testing.T) {
	m := &menu{options: []string{"a", "b", "c"}, notes: []string{"", "", ""}}
	for _, k := range []string{keyDown, keyDown, keyDown, keyUp, "k"} { // wraps around
		if done, abort := m.handle(k); done || abort {
			t.Fatalf("%q ended the menu", k)
		}
	}
	if m.cur != 1 { // 0 → 1 → 2 → 0 → 2 → 1
		t.Errorf("cur = %d, want 1", m.cur)
	}
	if done, _ := m.handle("3"); !done || m.cur != 2 {
		t.Errorf("a number picks at once: done=%v cur=%d", done, m.cur)
	}
	for _, k := range []string{"\x03", "\x04", "\x1b", "q"} {
		if _, abort := (&menu{options: []string{"a"}}).handle(k); !abort {
			t.Errorf("%q must cancel", k)
		}
	}

	multi := &menu{options: []string{"a", "b"}, notes: []string{"", ""}, multi: true, checked: []bool{true, false}}
	for _, k := range []string{keySpace, keyDown, keySpace, "2"} { // a number only moves in a checklist
		if done, _ := multi.handle(k); done {
			t.Fatalf("%q ended the checklist", k)
		}
	}
	if multi.checked[0] || !multi.checked[1] || multi.cur != 1 {
		t.Errorf("checked = %v cur = %d", multi.checked, multi.cur)
	}
	if done, _ := multi.handle(keyEnter); !done {
		t.Error("Enter confirms")
	}
	ls := multi.lines(&prompter{})
	if len(ls) != 3 || !strings.Contains(ls[0], "[ ] a") || !strings.Contains(ls[1], "❯ [x] b") || !strings.Contains(ls[2], "Space toggles") {
		t.Errorf("lines = %q", ls)
	}
}

func TestReadKey(t *testing.T) {
	in := byteReader{strings.NewReader("\x1b[Bx\r")}
	var got []string
	for range 3 {
		k, err := readKey(in)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, k)
	}
	if got[0] != keyDown || got[1] != "x" || got[2] != keyEnter {
		t.Errorf("keys = %q", got)
	}
}

// TestPickManyByNumbers: without a terminal the checklist takes numbers.
func TestPickManyByNumbers(t *testing.T) {
	var out bytes.Buffer
	p := &prompter{in: byteReader{strings.NewReader("9\n2\n")}, out: &out, fd: -1}
	checked := []bool{true, false}
	if err := p.pickMany("Guards", []string{"a", "b"}, []string{"", ""}, checked); err != nil {
		t.Fatal(err)
	}
	if checked[0] || !checked[1] || !strings.Contains(out.String(), "enter numbers from 1 to 2") {
		t.Errorf("checked = %v\n%s", checked, out.String())
	}
}
