// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func writeFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "releases.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNotes(t *testing.T) {
	p := writeFile(t, `
- version: v0.2.0
  date: 2026-10-18
  headline: "Teams, in one line."
  title: Teams.
  items: [translation, budgets]
- version: v0.1.0
  date: 2026-10-16
  title: A proxy.
  items: [streaming]
`)
	out := t.TempDir()
	h, err := writeNotes(p, out, "v0.2.0")
	if err != nil || h != "Teams, in one line." {
		t.Fatalf("%q %v", h, err)
	}
	if h, _ := writeNotes(p, out, "v0.1.0"); h != "A proxy." {
		t.Errorf("no headline falls back to the title: %q", h)
	}
	if _, err := writeNotes(p, out, "v0.3.0"); err == nil || !strings.Contains(err.Error(), "no entry for v0.3.0") {
		t.Errorf("a release without an entry must fail: %v", err)
	}
	if h, err := writeNotes(p, out, "v0.3.0-rc.1"); err != nil || h != "" {
		t.Errorf("a prerelease needs no entry: %q %v", h, err)
	}
	var got []note
	raw, _ := os.ReadFile(filepath.Join(out, "releases.json"))
	if json.Unmarshal(raw, &got) != nil || len(got) != 2 || got[0].Items[1] != "budgets" || got[1].Headline != "" {
		t.Errorf("releases.json = %s", raw)
	}
	for body, want := range map[string]string{
		"- version: 0.1\n  date: 2026-10-16\n  title: x\n  items: [a]\n":                                                                     "not vX.Y.Z",
		"- version: v0.1.0\n  date: 16.10.\n  title: x\n  items: [a]\n":                                                                      "YYYY-MM-DD",
		"- version: v0.1.0\n  date: 2026-10-16\n  items: [a]\n":                                                                              "no title",
		"- version: v0.1.0\n  date: 2026-10-16\n  title: x\n  items: [a, b, c, d, e]\n":                                                      "one to four",
		"- version: v0.1.0\n  date: 2026-10-16\n  title: x\n  items: [a]\n- version: v0.2.0\n  date: 2026-10-18\n  title: y\n  items: [b]\n": "newest first",
		"- version: v0.1.0\n  date: 2026-10-16\n  title: x\n  items: [a]\n- version: v0.1.0\n  date: 2026-10-16\n  title: y\n  items: [b]\n": "twice",
		"version: [": "releases.yaml",
	} {
		if _, err := readNotes(writeFile(t, body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", body, err, want)
		}
	}
}

// The repository's own file is valid and names every release the
// CHANGELOG has, so a release can't fail on a missing entry.
func TestRepositoryNotes(t *testing.T) {
	notes, err := readNotes("../../docs/releases.yaml")
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, n := range notes {
		have[n.Version] = true
	}
	changelog, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\]`).FindAllStringSubmatch(string(changelog), -1) {
		if !have["v"+m[1]] {
			t.Errorf("CHANGELOG.md has %s, docs/releases.yaml doesn't", m[1])
		}
	}
	if notes[0].Headline == "" {
		t.Errorf("%s, the newest release, has no headline", notes[0].Version)
	}
}
