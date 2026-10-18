// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"strings"
	"testing"
)

func TestFold(t *testing.T) {
	for _, s := range []string{"", "ABC", "Hello World, THIS is ASCII text @[`{ 0123456789",
		"ÄÖÜ äöü Straße GROSS", "mixed ÄBCDEFGHIJKLMNOP xyz", "\xffBAD\xfe bytes", strings.Repeat("AbCdEfGh", 9)} {
		got, ok := Fold(s, nil)
		if !ok || len(got) != len(s) {
			t.Fatalf("%q: ok=%v len %d→%d", s, ok, len(s), len(got))
		}
		want := []byte(s)
		for i, r := range s { // byte-for-byte reference for valid runes
			lr := strings.ToLower(string(r))
			if r != '�' && len(lr) == len(string(r)) {
				copy(want[i:], lr)
			}
		}
		if string(got) != string(want) {
			t.Errorf("Fold(%q) = %q, want %q", s, got, want)
		}
	}
	// Every ASCII byte at every position of a SWAR word.
	for c := 0; c < 128; c++ {
		s := strings.Repeat(string(rune(c)), 16)
		got, _ := Fold(s, nil)
		if want := strings.ToLower(s); string(got) != want {
			t.Errorf("byte %#x: %q, want %q", c, got, want)
		}
	}
	if _, ok := Fold("İstanbul", nil); ok {
		t.Error("İ lowercases to a longer rune; Fold must report it")
	}
}

func TestMultiIndex(t *testing.T) {
	m := NewMultiIndex([]string{"he", "she", "his", "hers", ""})
	var got []string
	m.Find([]byte("ushers"), func(id, end int) {
		got = append(got, []string{"he", "she", "his", "hers"}[id]+"@"+string(rune('0'+end)))
	})
	if strings.Join(got, " ") != "she@4 he@4 hers@6" {
		t.Errorf("Find = %v", got)
	}
	n := 0
	m.Find([]byte("xyz"), func(int, int) { n++ })
	if n != 0 || m.Len() != 5 {
		t.Errorf("nothing to find: %d, len %d", n, m.Len())
	}
}
