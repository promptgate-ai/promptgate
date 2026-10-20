// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"strings"
	"testing"
)

func component(t *testing.T, name string, data any) string {
	t.Helper()
	var buf bytes.Buffer
	if err := newHarness(t, "").u.pages["home"].t.ExecuteTemplate(&buf, name, data); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return buf.String()
}

func TestComponents(t *testing.T) {
	for _, c := range []struct {
		name string
		data any
		want []string
	}{
		{"kpi", map[string]any{"Label": "Requests", "Value": "1,204", "Delta": "-3%", "Hint": "vs. yesterday", "Accent": true},
			[]string{"kpi accent", "1,204", `class="down">-3%`, "vs. yesterday"}},
		{"kpi", map[string]any{"Label": "Spend", "Value": "$4", "Delta": "+8%"}, []string{`class="up">&#43;8%`}},
		{"status", map[string]any{"Status": "ok", "Label": "Active"}, []string{`chip status ok`, `dot ok`, "Active"}},
		{"tabs", map[string]any{"Group": "ep", "Active": "b", "Tabs": []map[string]any{
			{"Key": "a", "Label": "A"}, {"Key": "b", "Label": "B"}, {"Key": "c", "Label": "C", "Href": "/c"}}},
			[]string{`data-tabs="ep"`, `class="tab active" data-tab="b" aria-selected="true"`, `href="/c"`}},
		{"code-block", "curl -H 'x: <y>'", []string{"data-copy", "curl -H &#39;x: &lt;y&gt;&#39;"}},
		{"empty", map[string]any{"Title": "No keys", "Text": "Create one"}, []string{"No keys", "Create one"}},
		{"row-menu-button", nil, []string{`aria-label="Actions"`, "data-menu-toggle"}},
		{"page-header", map[string]any{"Title": "Keys", "Eyebrow": "Security"}, []string{"<h1>Keys</h1>", "Security"}},
	} {
		out := component(t, c.name, c.data)
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: missing %q in\n%s", c.name, w, out)
			}
		}
		if m := cspViolation.FindString(out); m != "" {
			t.Errorf("%s: %q breaks the CSP", c.name, m)
		}
	}
}

func TestIcons(t *testing.T) {
	for _, s := range nav {
		for _, it := range s.Items {
			if _, ok := icons[it.Icon]; !ok {
				t.Errorf("nav %s: unknown icon %q", it.Key, it.Icon)
			}
		}
	}
	if got := string(icon("nope", 12)); !strings.Contains(got, `width="12"`) || !strings.Contains(got, "<circle") {
		t.Errorf("fallback icon: %s", got)
	}
	if got := string(icon("dots", 14)); !strings.Contains(got, `fill="currentColor"`) {
		t.Errorf("dots must be filled: %s", got)
	}
}

func TestDict(t *testing.T) {
	d := newHarness(t, "").u.funcs()["dict"].(func(...any) (map[string]any, error))
	if _, err := d("a"); err == nil {
		t.Error("odd arguments must fail")
	}
	if _, err := d(1, 2); err == nil {
		t.Error("non-string keys must fail")
	}
}
