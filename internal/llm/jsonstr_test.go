// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package llm

import (
	"encoding/json"
	"testing"
)

func TestAppendJSONString(t *testing.T) {
	for _, s := range []string{"", "plain", `quote " back \ slash`, "nl\n cr\r tab\t bell\x07 nul\x00",
		"ünïcödé 日本 🎉", "bad \xff utf8", "sep    ", "<html> & </html>"} {
		got := AppendJSONString(nil, s)
		var back string
		if err := json.Unmarshal(got, &back); err != nil {
			t.Fatalf("%q → %s: %v", s, got, err)
		}
		want := s
		if s == "bad \xff utf8" {
			want = "bad � utf8"
		}
		if back != want {
			t.Errorf("%q → %s → %q", s, got, back)
		}
	}
	if got := string(AppendJSONString([]byte("x="), "a<b")); got != `x="a<b"` {
		t.Errorf("no HTML escaping, prefix kept: %s", got)
	}
}

func BenchmarkAppendJSONString(b *testing.B) {
	buf := make([]byte, 0, 64)
	b.ReportAllocs()
	for b.Loop() {
		buf = AppendJSONString(buf[:0], "lorem ipsum \"dolor\"\n")
	}
}
