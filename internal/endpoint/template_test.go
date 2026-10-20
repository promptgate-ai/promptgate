// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"strings"
	"testing"
)

func names(known ...string) func(string) (int, bool) {
	return func(n string) (int, bool) {
		for i, k := range known {
			if k == n {
				return i, true
			}
		}
		return 0, false
	}
}

func TestTemplateRender(t *testing.T) {
	cases := []struct{ src, want string }{
		{"", ""},
		{"plain text", "plain text"},
		{"Hi {{name}}!", "Hi Ada!"},
		{"{{ name }} / {{  lang  }}", "Ada / de"},
		{"{{name}}{{name}}", "AdaAda"},
		{`literal \{{ name }}`, "literal {{ name }}"},
		{"{{#each items}} and {{ 'x' }} stay", "{{#each items}} and {{ 'x' }} stay"},
		{`{"a":{{"b":1}}}`, `{"a":{{"b":1}}}`},
		{"unclosed {{ name", "unclosed {{ name"},
		{"$5 and ${HOME}", "$5 and ${HOME}"},
	}
	for _, c := range cases {
		tpl, err := parseTemplate(c.src, names("name", "lang"))
		if err != nil {
			t.Fatalf("%q: %v", c.src, err)
		}
		if got := tpl.Render([]string{"Ada", "de"}); got != c.want {
			t.Errorf("%q rendered %q, want %q", c.src, got, c.want)
		}
	}
}

func TestTemplateRejectsUnknownPlaceholder(t *testing.T) {
	_, err := parseTemplate("Hello {{ nmae }}", names("name"))
	if err == nil || !strings.Contains(err.Error(), "nmae") {
		t.Fatalf("err = %v", err)
	}
}

// A value that looks like a placeholder is inserted as text, never
// expanded: rendering does not re-parse.
func TestTemplateValuesAreNotExpanded(t *testing.T) {
	tpl, err := parseTemplate("{{ a }}|{{ b }}", names("a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if got := tpl.Render([]string{"{{ b }}", "secret"}); got != "{{ b }}|secret" {
		t.Errorf("got %q", got)
	}
}

func TestTemplateUsesAndEmpty(t *testing.T) {
	tpl, _ := parseTemplate("x {{ b }}", names("a", "b"))
	if tpl.Uses(0) || !tpl.Uses(1) || tpl.Empty() {
		t.Error("Uses/Empty wrong")
	}
	var none *Template
	if !none.Empty() || none.Uses(0) || none.Render(nil) != "" {
		t.Error("nil template must be empty")
	}
}

func FuzzTemplate(f *testing.F) {
	for _, s := range []string{"", "{{ a }}", `\{{`, "{{{{a}}}}", "{{ a }}{{", "}}{{a}}{{"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		tpl, err := parseTemplate(src, names("a"))
		if err != nil {
			return
		}
		// With the value "a" itself, rendering must not panic and must
		// keep every literal byte that isn't part of a placeholder.
		out := tpl.Render([]string{"a"})
		if !strings.Contains(src, "{{") && !strings.Contains(src, `\`) && out != src {
			t.Fatalf("plain %q rendered %q", src, out)
		}
	})
}

func BenchmarkTemplateRender(b *testing.B) {
	tpl, _ := parseTemplate(strings.Repeat("You summarise tickets for {{ product }}. ", 20)+"Ticket: {{ body }}", names("product", "body"))
	vals := []string{"PromptGate", strings.Repeat("x", 2000)}
	b.ReportAllocs()
	for b.Loop() {
		_ = tpl.Render(vals)
	}
}
