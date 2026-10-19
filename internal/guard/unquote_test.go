// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"encoding/json"
	"testing"
	"unicode/utf8"
)

func TestUnquote(t *testing.T) {
	for lit, want := range map[string]string{
		`"plain"`:                "plain",
		`"a\"b\\c\/d\b\f\n\r\t"`: "a\"b\\c/d\b\f\n\r\t",
		`"\u001b[1mä€"`:          "\x1b[1mä€",
		`"😀 ok"`:                 "😀 ok",
		`"\ud83d lone"`:          "� lone",
		`"\ude00\ud83dA"`:        "��A",
	} {
		if got, err := unquote([]byte(lit)); err != nil || got != want {
			t.Errorf("unquote(%s) = %q, %v; want %q", lit, got, err, want)
		}
	}
	for _, lit := range []string{`"\x"`, `"\u12"`, `"\u12g4"`, `"\"`, `"a\ud83d\u"`} {
		if _, err := unquote([]byte(lit)); err == nil {
			t.Errorf("unquote(%s): want error", lit)
		}
	}
}

// FuzzUnquote checks the decoder against encoding/json: wherever the
// standard library accepts a literal of valid UTF-8, both decode it
// alike. (Invalid UTF-8 stays as it is here, as it always did in
// strings without escapes; encoding/json would substitute U+FFFD.)
func FuzzUnquote(f *testing.F) {
	for _, s := range []string{`"aä"`, `"😀"`, `"\ud800x"`, `"\\\""`, `"\t"`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, lit string) {
		var want string
		// The walker passes exactly one literal, quotes included.
		if len(lit) < 2 || lit[0] != '"' || lit[len(lit)-1] != '"' || !utf8.ValidString(lit) ||
			json.Unmarshal([]byte(lit), &want) != nil {
			return
		}
		got, err := unquote([]byte(lit))
		if err != nil || got != want {
			t.Fatalf("unquote(%q) = %q, %v; encoding/json: %q", lit, got, err, want)
		}
	})
}
