// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package llm

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestAppendJSONString(t *testing.T) {
	for _, s := range []string{"", "plain", `quote " back \ slash`, "nl\n cr\r tab\t bell\x07 nul\x00",
		"ünïcödé 日本 🎉", "bad \xff utf8", "sep \u2028 \u2029", "<html> & </html>"} {
		got := AppendJSONString(nil, s)
		var back string
		if err := json.Unmarshal(got, &back); err != nil {
			t.Fatalf("%q → %s: %v", s, got, err)
		}
		want := s
		if s == "bad \xff utf8" {
			want = "bad \ufffd utf8"
		}
		if back != want {
			t.Errorf("%q → %s → %q", s, got, back)
		}
	}
	if got := string(AppendJSONString([]byte("x="), "a<b")); got != `x="a<b"` {
		t.Errorf("no HTML escaping, prefix kept: %s", got)
	}
}

// marshal is encoding/json's output without HTML escaping.
func marshal(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// The exact bytes match encoding/json, not just the decoded value: a
// round trip can't tell a raw U+2028 from its escape.
func TestAppendJSONStringBytes(t *testing.T) {
	for _, s := range []string{"sep \u2028 \u2029 end", "bad \xff\xfe utf8", "ctl \x01\x1f\x7f", "mix \"q\" \\ \n é 🎉"} {
		if got, want := string(AppendJSONString(nil, s)), marshal(s); got != want {
			t.Errorf("%q: got %s, want %s", s, got, want)
		}
	}
}

func FuzzAppendJSONString(f *testing.F) {
	for _, s := range []string{"a\u2028b", "\xff", "\"\\", "é\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, want := string(AppendJSONString(nil, s)), marshal(s); got != want {
			t.Fatalf("%q: got %s, want %s", s, got, want)
		}
	})
}

func BenchmarkAppendJSONString(b *testing.B) {
	buf := make([]byte, 0, 64)
	b.ReportAllocs()
	for b.Loop() {
		buf = AppendJSONString(buf[:0], "lorem ipsum \"dolor\"\n")
	}
}
