// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `
[allowlist]
paths = ['''vendor/''']
regexes = ['''^true$''']
stopwords = ["ExampleWord"]

[[rules]]
id = "acme-token"
regex = '''(?i)\b(?:acme|acmecorp)_tok_([a-z0-9]{32})\b'''
keywords = ["acme"]
entropy = 3
secretGroup = 1
[[rules.allowlists]]
condition = "AND"
regexTarget = "match"
regexes = ['''test''']
stopwords = ["dummy"]
[[rules.allowlists]]
paths = ['''only/paths''']

[[rules]]
id = "path-only"
path = '''\.pem$'''

[[rules]]
id = "vault-service-token"
regex = '''\b((?:hvs\.[\w-]{90,120}|s\.(?i:[a-z0-9]{24})))'''
keywords = ["hvs.", "s."]

[[rules]]
id = "loose"
regex = '''[a-z]+key=\w+'''
keywords = ["key="]
`

func TestConvert(t *testing.T) {
	tab, err := convert([]byte(sample), "2026-10-18")
	if err != nil {
		t.Fatal(err)
	}
	if len(tab.Rules) != 3 || tab.Generated != "2026-10-18" || !strings.Contains(tab.Source, "MIT") {
		t.Fatalf("table = %+v", tab)
	}
	if len(tab.Global.Regexes) != 1 || tab.Global.Stopwords[0] != "exampleword" {
		t.Errorf("global = %+v", tab.Global)
	}
	acme := tab.Rules[0]
	// "_tok_" is in every match and longer than "acme": it becomes the
	// keyword, and windows only need to reach as far as a match can —
	// conservatively: (?i)[a-z] includes the three-byte Kelvin sign.
	if acme.Kind != "acme_token" || acme.Keywords[0] != "_tok_" || !acme.Anchored || acme.Group != 1 ||
		acme.Entropy != 3 || acme.Reach != 8+5+32*3 {
		t.Errorf("acme = %+v", acme)
	}
	if len(acme.Allow) != 1 || !acme.Allow[0].All || acme.Allow[0].Target != "match" || acme.Allow[0].Stopwords[0] != "dummy" {
		t.Errorf("allow = %+v", acme.Allow)
	}
	if v := tab.Rules[2]; v.Kind != "vault_service_token" || v.Keywords[0] != "hvs." || !v.Anchored {
		t.Errorf("override = %+v", v)
	}
	// "key=" is in every match; the reach is unbounded, so the guard's
	// default window applies.
	if l := tab.Rules[1]; l.Kind != "loose" || !l.Anchored || l.Reach != 0 || l.Keywords[0] != "key=" {
		t.Errorf("loose = %+v", l)
	}
}

func TestConvertErrors(t *testing.T) {
	for want, doc := range map[string]string{
		"bad":              `[[rules]]` + "\n" + `id = "bad"` + "\n" + `regex = '''(?<=x)'''`,
		"global allowlist": "[allowlist]\nregexes = ['''(''']",
		"toml":             "rules = [",
		"bad-allow":        "[[rules]]\nid = \"bad-allow\"\nregex = '''x'''\n[[rules.allowlists]]\nregexes = ['''(''']",
	} {
		if _, err := convert([]byte(doc), "d"); err == nil || (want != "toml" && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestLiterals(t *testing.T) {
	for expr, want := range map[string]string{
		`abc(?:d|e)fghi`:                      "fghi",
		`(?:administrator_password|password)`: "password",
		`x+`:                                  "x",
		`(?:foo)?bar`:                         "bar",
		`[a-z]{3}`:                            "",
		`(`:                                   "",
	} {
		if got := requiredLiteral(expr); got != want {
			t.Errorf("requiredLiteral(%q) = %q, want %q", expr, got, want)
		}
	}
	for expr, want := range map[string]int{`ab{2,3}`: 4, `a|bcd`: 3, `x*`: -1, `\bq\.$`: 2, `(`: -1, `.`: 4, `[ä]`: 2, `x{2,}`: -1} {
		if got := maxLen(expr); got != want {
			t.Errorf("maxLen(%q) = %d, want %d", expr, got, want)
		}
	}
}

func TestMain(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "g.toml"), filepath.Join(dir, "s.json")
	_ = os.WriteFile(in, []byte(sample), 0o600)
	os.Args = []string{"gensecrets", "-in", in, "-out", out}
	main()
	if b, err := os.ReadFile(out); err != nil || !strings.Contains(string(b), `"acme_token"`) {
		t.Errorf("output: %s %v", b, err)
	}
}
