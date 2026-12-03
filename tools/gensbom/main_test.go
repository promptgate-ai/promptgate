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
	"time"

	"github.com/promptgate-ai/promptgate/tools/internal/thirdparty"
)

func TestLicenseID(t *testing.T) {
	for text, want := range map[string]string{
		"Permission is hereby granted, free of charge, to any person":                                "MIT",
		"Apache License\n Version 2.0, January 2004":                                                 "Apache-2.0",
		"MIT part: Permission is hereby granted, free of charge … Apache License Version 2.0":        "MIT AND Apache-2.0",
		"Redistribution and use in source and binary forms … Neither the name of Google":             "BSD-3-Clause",
		"Redistribution and use in source and binary forms, with or without modification":            "BSD-2-Clause",
		"This software is provided 'as-is' … Altered source versions must be plainly marked as such": "Zlib",
		"Permission to use, copy, modify, and/or distribute this software for any purpose":           "ISC",
		"GNU GENERAL PUBLIC LICENSE Version 3":                                                       "",
	} {
		if got := licenseID(text); got != want {
			t.Errorf("%.40q: %q, want %q", text, got, want)
		}
	}
}

func TestBuildIsStable(t *testing.T) {
	in := input{version: "1.2.3", goVersion: "go1.27.2", when: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC),
		mods: []mod{{Module: thirdparty.Module{Path: "example.com/a", Version: "v1.0.0", Targets: []string{"windows/amd64"}},
			license: "MIT AND Apache-2.0", zipSHA: "ab"}}}
	a, _ := json.Marshal(build(in))
	b, _ := json.Marshal(build(in))
	if string(a) != string(b) {
		t.Fatal("the same input gave different documents")
	}
	s := string(a)
	for _, want := range []string{`"specVersion":"1.6"`, `"timestamp":"2026-12-03T10:00:00Z"`, `"purl":"pkg:golang/example.com/a@v1.0.0"`,
		`"expression":"MIT AND Apache-2.0"`, `"name":"promptgate:targets","value":"windows/amd64"`, `"alg":"SHA-256","content":"ab"`,
		`"purl":"pkg:golang/stdlib@1.27.2"`, `"id":"BUSL-1.1"`, `"id":"OFL-1.1"`, `"name":"gitleaks"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s", want)
		}
	}
	if !regexp.MustCompile(`"serialNumber":"urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}"`).MatchString(s) {
		t.Error("serial number is not a UUID")
	}
	if escape("github.com/BurntSushi/toml") != "github.com/!burnt!sushi/toml" {
		t.Error("escape")
	}
}

// The real module graph builds, every license recognised.
func TestRun(t *testing.T) {
	t.Chdir("../..")
	out := filepath.Join(t.TempDir(), "s.json")
	if err := run("0.0.0", "2026-12-03T10:00:00Z", out, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), `"name": "modernc.org/sqlite"`) || !strings.Contains(string(b), "inconshreveable/mousetrap") {
		t.Errorf("modules missing:\n%.600s", b)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "1764756000")
	if when, err := releaseTime(""); err != nil || when.Unix() != 1764756000 {
		t.Errorf("SOURCE_DATE_EPOCH: %v %v", when, err)
	}
}
