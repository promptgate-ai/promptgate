// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package lists

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDecode(t *testing.T) {
	s, err := Decode(map[string]any{"url": "https://lists.example/terms?token=s3cret", "into": "deny"})
	if err != nil || s.Format != FormatLines || time.Duration(s.Refresh) != DefaultRefresh || s.Into != "deny" {
		t.Fatalf("%+v %v", s, err)
	}
	if s.Name() != "https://lists.example/terms" {
		t.Errorf("name keeps the query, which may hold a token: %s", s.Name())
	}
	if s, _ := Decode(map[string]any{"file": "terms.JSON"}); s.Format != FormatJSON {
		t.Errorf("a .json file reads as JSON: %s", s.Format)
	}
	for _, bad := range []map[string]any{
		{},
		{"file": "a", "url": "https://b"},
		{"file": "a", "refresh": "1h"},
		{"file": "a", "required": true},
		{"url": "ftp://x/y"},
		{"url": "https://x", "refresh": "1s"},
		{"file": "a", "format": "csv"},
		{"file": "a", "field": "terms"},
		{"file": "a", "typo": 1},
	} {
		if _, err := Decode(bad); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

func TestParse(t *testing.T) {
	lines := Source{Format: FormatLines}
	got, _ := lines.Parse([]byte("\ufeffAtlas\r\n# a comment\n\n  Project Nova  \nzeta\n"))
	if !slices.Equal(got, []string{"Atlas", "Project Nova", "zeta"}) {
		t.Errorf("lines: %q", got)
	}
	arr := Source{Format: FormatJSON}
	if got, err := arr.Parse([]byte(`["a", " b ", ""]`)); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("array: %q %v", got, err)
	}
	nested := Source{Format: FormatJSON, Field: "data.terms"}
	if got, err := nested.Parse([]byte(`{"data":{"terms":["x"]}}`)); err != nil || !slices.Equal(got, []string{"x"}) {
		t.Errorf("field: %q %v", got, err)
	}
	for _, bad := range []struct {
		s   Source
		raw string
	}{
		{arr, `{"terms":[]}`}, {arr, `[1]`}, {arr, `nope`},
		{nested, `{"data":[]}`}, {nested, `{"data":{}}`},
	} {
		if _, err := bad.s.Parse([]byte(bad.raw)); err == nil {
			t.Errorf("%s with field %q: no error", bad.raw, bad.s.Field)
		}
	}
}

func TestLocal(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "words.txt")
	_ = os.WriteFile(file, []byte("a\nb\n"), 0o600)
	l := Local{Dir: filepath.Join(dir, "cache")}
	if got, err := l.Entries(Source{File: file, Format: FormatLines}); err != nil || len(got) != 2 {
		t.Errorf("file: %v %v", got, err)
	}
	if _, err := l.Entries(Source{File: filepath.Join(dir, "missing.txt")}); err == nil {
		t.Error("missing file: no error")
	}
	url := Source{URL: "https://x/y", Format: FormatLines}
	if got, err := l.Entries(url); got != nil || err != nil {
		t.Errorf("url without a copy: %v %v", got, err)
	}
	url.Required = true
	if _, err := l.Entries(url); err == nil || !strings.Contains(err.Error(), "not fetched yet") {
		t.Errorf("required url without a copy: %v", err)
	}
	if _, err := (Local{}).Entries(url); err == nil {
		t.Error("required url without a data directory: no error")
	}
	_ = writeFile(l.body(url), []byte("c\n"))
	if got, err := l.Entries(url); err != nil || !slices.Equal(got, []string{"c"}) {
		t.Errorf("url with a copy: %v %v", got, err)
	}
	if info, err := os.Stat(l.body(url)); err != nil || (info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/') {
		t.Errorf("copy readable by others: %v", info.Mode())
	}
	other := url
	other.Headers = map[string]string{"Authorization": "Bearer t"}
	if other.key() == url.key() {
		t.Error("other headers share a copy")
	}
}
