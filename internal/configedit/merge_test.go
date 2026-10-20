// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configedit

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func mapping(t *testing.T, s string) *yaml.Node {
	t.Helper()
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(s), &n); err != nil {
		t.Fatal(err)
	}
	return n.Content[0]
}

func TestMerge(t *testing.T) {
	const file = `version: 1

endpoints:
  ticket:
    model: fast            # cheap and quick
    params: {temperature: 0.2}
    # The prompt.
    template: |
      Summarise {{ body }}
    disabled: true
`
	got := edit(t, file, func(d *Doc) error {
		return d.Merge(mapping(t, "model: fast\nparams:\n  temperature: 0.2\ntemplate: \"Summarise {{ body }}\\n\"\nsystem: Be short.\n"), "endpoints", "ticket")
	})
	for _, keep := range []string{"model: fast            # cheap and quick", "params: {temperature: 0.2}", "# The prompt.", "template: |"} {
		if !strings.Contains(got, keep) {
			t.Errorf("unchanged values keep their layout: lost %q\n%s", keep, got)
		}
	}
	if strings.Contains(got, "disabled") || !strings.Contains(got, "    system: Be short.\n") {
		t.Errorf("removed and added keys:\n%s", got)
	}

	got = edit(t, file, func(d *Doc) error { return d.Merge(mapping(t, "model: smart\n"), "endpoints", "chat") })
	if !strings.Contains(got, "  chat:\n    model: smart\n") || !strings.Contains(got, "ticket:") {
		t.Errorf("a new endpoint is added:\n%s", got)
	}
	got = edit(t, "# chat endpoint\nmodel: a # m\nstream: false\n", func(d *Doc) error {
		return d.Merge(mapping(t, "model: b\nstream: false\n"))
	})
	if got != "# chat endpoint\nmodel: b # m\nstream: false\n" {
		t.Errorf("whole-file merge: %q", got)
	}
	d, _ := Parse([]byte("a: 1\n"))
	if err := d.Merge(&yaml.Node{Kind: yaml.ScalarNode}); err == nil {
		t.Error("merging a scalar must fail")
	}
}

func TestSame(t *testing.T) {
	a, b := mapping(t, "x: {a: 1, b: [1, 2]}\n"), mapping(t, "x:\n  b:\n    - 1\n    - 2\n  a: 1\n")
	if !Same(a, b) {
		t.Error("same data, other layout")
	}
	n, _ := Node(map[string]int{"x": 2})
	if Same(a, n) {
		t.Error("different data")
	}
}
