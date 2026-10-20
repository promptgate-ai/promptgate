// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLicenseText(t *testing.T) {
	dir := t.TempDir()
	if _, err := licenseText(dir); err == nil {
		t.Error("missing license must fail")
	}
	_ = os.WriteFile(filepath.Join(dir, "COPYING"), []byte("  BSD text \n"), 0o600)
	if s, err := licenseText(dir); err != nil || s != "BSD text" {
		t.Errorf("%q %v", s, err)
	}
}

func TestRender(t *testing.T) {
	out := string(render([]module{{path: "example.com/a", version: "v1.0.0"}}, map[string]string{"example.com/a": "MIT A"}, []string{"OFL SG", "OFL JBM"}))
	for _, want := range []string{"# Third-party notices", "**gitleaks**", "**LiteLLM**", "### example.com/a v1.0.0", "```\nMIT A\n```", "### Space Grotesk", "```\nOFL JBM\n```"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

// The committed files match what the generator produces now.
func TestCommittedNoticesAreCurrent(t *testing.T) {
	wd, _ := os.Getwd()
	root := filepath.Join(wd, "../..")
	t.Chdir(root)
	if err := run([]string{"THIRD_PARTY_NOTICES.md", "internal/notices/THIRD_PARTY_NOTICES.md"}, true); err != nil {
		t.Error(err)
	}
	if err := run([]string{filepath.Join(t.TempDir(), "x.md")}, true); err == nil {
		t.Error("a missing file must be out of date")
	}
	out := filepath.Join(t.TempDir(), "n.md")
	if err := run([]string{out}, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "modernc.org/sqlite") {
		t.Error("generated file lacks a linked module")
	}
}
