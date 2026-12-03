// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import "testing"

func TestEncodings(t *testing.T) {
	if n := len([]rune(macHigh)); n != 128 {
		t.Errorf("macHigh has %d", n)
	}
	if n := len([]rune(cp1252)); n != 32 {
		t.Errorf("cp1252 has %d", n)
	}
	if n := len([]rune(pdfDocHigh)); n != 33 {
		t.Errorf("pdfDocHigh has %d", n)
	}
	for code, want := range map[[2]any]rune{
		{&winAnsi, 0x80}: '€', {&winAnsi, 0xE4}: 'ä', {&macRoman, 0x8A}: 'ä', {&macRoman, 0xD5}: '’',
		{&standard, 0x27}: '’', {&standard, 0xFB}: 'ß', {&pdfDoc, 0x84}: '—', {&pdfDoc, 0xFC}: 'ü',
	} {
		if got := code[0].(*[256]rune)[code[1].(int)]; got != want {
			t.Errorf("%v: %q, want %q", code[1], got, want)
		}
	}
	for name, want := range map[string]rune{"a": 'a', "adieresis": 'ä', "germandbls": 'ß', "quoteright": '’',
		"uni20AC": '€', "u1F600": '😀', "zero.oldstyle": '0', "g123": 0, "uacute": 'ú', "space": ' '} {
		if got := glyphRune(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
