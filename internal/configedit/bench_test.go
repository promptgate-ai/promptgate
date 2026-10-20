// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configedit

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkEdit: one value changed in a config of 2,000 lines indented
// by four spaces — the encoder writes two, so no line matches as-is and
// the layout restore does the most work it can.
func BenchmarkEdit(b *testing.B) {
	var s strings.Builder
	for i := range 400 {
		fmt.Fprintf(&s, "section%d:\n    a: 1    # comment\n    b: two\n\n    c: [1, 2]\n", i)
	}
	raw := []byte(s.String())
	for b.Loop() {
		d, err := Parse(raw)
		if err != nil {
			b.Fatal(err)
		}
		if err := d.Set(2, "section200", "a"); err != nil {
			b.Fatal(err)
		}
		if _, err := d.Bytes(); err != nil {
			b.Fatal(err)
		}
	}
}
