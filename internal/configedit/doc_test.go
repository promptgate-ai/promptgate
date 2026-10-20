// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configedit

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

const sample = `# PromptGate config
version: 1

server:
  listen: 127.0.0.1:7878   # where clients connect
  max_body_bytes: 1000

providers:
  openai:
    api_key: ${OPENAI_API_KEY}   # never inline
    headers: {X-A: "two  spaces"}

# Budgets cap spend.
budgets:
  total: {daily_usd: 5}
logging:
  store: default     # SQLite
  console: auto      # lines

`

func edit(t *testing.T, raw string, fn func(*Doc) error) string {
	t.Helper()
	d, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := fn(d); err != nil {
		t.Fatal(err)
	}
	out, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestUnchangedRoundTrip(t *testing.T) {
	if got := edit(t, sample, func(*Doc) error { return nil }); got != sample {
		t.Errorf("an untouched file must come back byte for byte:\n%s", got)
	}
}

func TestSetChangesOnlyItsLine(t *testing.T) {
	got := edit(t, sample, func(d *Doc) error { return d.Set(2000, "server", "max_body_bytes") })
	diff := textdiff.Lines(Lines([]byte(sample)), Lines([]byte(got)))
	if r, a := textdiff.Count(diff); r != 1 || a != 1 || !strings.Contains(got, "  max_body_bytes: 2000\n") {
		t.Errorf("-%d +%d:\n%s", r, a, got)
	}
	for _, keep := range []string{"listen: 127.0.0.1:7878   # where clients connect", "${OPENAI_API_KEY}   # never inline",
		"\n\nproviders:", "# Budgets cap spend.", "store: default     # SQLite", `"two  spaces"`} {
		if !strings.Contains(got, keep) {
			t.Errorf("lost %q", keep)
		}
	}
}

func TestSetKeepsComments(t *testing.T) {
	got := edit(t, sample, func(d *Doc) error { return d.Set("0.0.0.0:7878", "server", "listen") })
	if !strings.Contains(got, "listen: 0.0.0.0:7878 # where clients connect") {
		t.Errorf("the line comment must stay:\n%s", got)
	}
}

func TestSetCreatesAndDeletes(t *testing.T) {
	got := edit(t, sample, func(d *Doc) error {
		if err := d.Set("127.0.0.1:9464", "metrics", "listen"); err != nil {
			return err
		}
		if !d.Delete("logging", "console") || d.Delete("logging", "nope") || d.Delete() {
			t.Error("delete")
		}
		return d.Set(map[string]any{"daily_usd": 9}, "budgets", "keys", "shop")
	})
	var v map[string]any
	if err := yaml.Unmarshal([]byte(got), &v); err != nil {
		t.Fatal(err)
	}
	if v["metrics"].(map[string]any)["listen"] != "127.0.0.1:9464" {
		t.Errorf("new section: %v", v["metrics"])
	}
	if _, ok := v["logging"].(map[string]any)["console"]; ok || strings.Contains(got, "# lines") {
		t.Error("deleted key and its comment must go")
	}
	if !strings.Contains(got, "    shop:\n      daily_usd: 9") {
		t.Errorf("nested create:\n%s", got)
	}
}

func TestSetEdgeCases(t *testing.T) {
	if got := edit(t, "", func(d *Doc) error { return d.Set(1, "a", "b") }); got != "a:\n  b: 1\n" {
		t.Errorf("empty file: %q", got)
	}
	if got := edit(t, "metrics:\n", func(d *Doc) error { return d.Set("x", "metrics", "listen") }); got != "metrics:\n  listen: x\n" {
		t.Errorf("null section: %q", got)
	}
	d, _ := Parse([]byte("keys:\n  - a\n"))
	if err := d.Set(1, "keys", "x"); err == nil || !strings.Contains(err.Error(), "keys is a list") {
		t.Errorf("into a list: %v", err)
	}
	if err := d.Set(1); err == nil {
		t.Error("empty path")
	}
	for _, k := range []string{"", "a\tb", "a\nb"} {
		if err := d.Set(1, "x", k); err == nil {
			t.Errorf("key %q must be refused", k)
		}
	}
	if _, err := Parse([]byte("- a\n")); err == nil {
		t.Error("a list document must be refused")
	}
	if _, err := Parse([]byte("a: [")); err == nil {
		t.Error("broken YAML")
	}
	if d.Get("keys", "x") != nil || d.Get("nope") != nil || d.Get("keys") == nil {
		t.Error("get")
	}
	// A value change of spaces only is a change.
	if got := edit(t, "a: \"x  y\"  # c\n", func(d *Doc) error { return d.Set("x y", "a") }); !strings.Contains(got, "x y") || strings.Contains(got, "x  y") {
		t.Errorf("whitespace change lost: %q", got)
	}
}

func FuzzEdit(f *testing.F) {
	f.Add(sample, "server", "listen", "v")
	f.Add("a: 1 # c\n\n\nb:\n  c: 'x # y'\n", "b", "c", "#z")
	f.Add("# only a comment\n", "x", "y", "")
	f.Fuzz(func(t *testing.T, raw, k1, k2, val string) {
		var before map[string]any
		if yaml.Unmarshal([]byte(raw), &before) != nil {
			return // not a mapping of plain keys: no config file either
		}
		d, err := Parse([]byte(raw))
		if err != nil || k1 == "" || k2 == "" {
			return
		}
		if d.Set(val, k1, k2) != nil {
			return
		}
		out, err := d.Bytes()
		if err != nil {
			return
		}
		var got map[string]any
		if err := yaml.Unmarshal(out, &got); err != nil {
			t.Fatalf("output doesn't parse: %v\n%q", err, out)
		}
		inner, _ := got[k1].(map[string]any)
		if !reflect.DeepEqual(inner[k2], val) && !(val == "" && inner[k2] == nil) {
			if _, isStr := inner[k2].(string); isStr {
				t.Fatalf("%s.%s = %#v, want %q\n%s", k1, k2, inner[k2], val, out)
			}
		}
		for _, c := range []string{"# c", "# only a comment"} {
			if strings.Contains(raw, c) && !strings.Contains(string(out), c) && strings.Count(raw, "#") == 1 {
				t.Fatalf("comment %q lost:\n%s", c, out)
			}
		}
	})
}
