// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command gensbom writes the software bill of materials of a release:
// CycloneDX 1.6 JSON listing every Go module the promptgate binary links
// on any release target (with its license, the SHA-256 of its source
// archive and the targets it is linked on), the Go standard library, and
// the data and fonts the binary embeds. GoReleaser runs it before the
// build, and the file goes into the signed checksums.txt:
//
//	go run ./tools/gensbom -version 0.12.1 -date 2026-12-03T10:00:00Z -out sbom/promptgate.cdx.json
//
// With -check it only builds the SBOM, and fails when a module's
// license isn't one it recognises — so CI catches a new dependency
// whose license someone has to look at.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/tools/internal/thirdparty"
)

func main() {
	version := flag.String("version", "dev", "the release version, without v")
	date := flag.String("date", "", "the release time, RFC 3339 (default: SOURCE_DATE_EPOCH, else now)")
	out := flag.String("out", "sbom/promptgate.cdx.json", "output file")
	check := flag.Bool("check", false, "build the SBOM and check every license is known, write nothing")
	flag.Parse()
	if err := run(*version, *date, *out, *check); err != nil {
		fmt.Fprintln(os.Stderr, "gensbom:", err)
		os.Exit(1)
	}
}

func run(version, date, out string, check bool) error {
	when, err := releaseTime(date)
	if err != nil {
		return err
	}
	mods, err := thirdparty.Modules("./cmd/promptgate")
	if err != nil {
		return err
	}
	goVersion, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		return err
	}
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		return err
	}
	in := input{version: strings.TrimPrefix(version, "v"), when: when, goVersion: strings.TrimSpace(string(goVersion))}
	for _, m := range mods {
		text, err := thirdparty.LicenseText(m.Dir)
		if err != nil {
			return fmt.Errorf("%s: %w", m.Path, err)
		}
		id := licenseID(text)
		if id == "" {
			return fmt.Errorf("%s: license not recognised — look at it and teach licenseID", m.Path)
		}
		in.mods = append(in.mods, mod{Module: m, license: id, zipSHA: zipHash(strings.TrimSpace(string(cache)), m)})
	}
	b, err := json.MarshalIndent(build(in), "", "  ")
	if err != nil || check {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	return os.WriteFile(out, append(b, '\n'), 0o644)
}

// releaseTime is -date, else SOURCE_DATE_EPOCH (reproducible builds),
// else now.
func releaseTime(date string) (time.Time, error) {
	if date != "" {
		return time.Parse(time.RFC3339, date)
	}
	if s := os.Getenv("SOURCE_DATE_EPOCH"); s != "" {
		var sec int64
		if _, err := fmt.Sscan(s, &sec); err != nil {
			return time.Time{}, errors.New("SOURCE_DATE_EPOCH is not a number")
		}
		return time.Unix(sec, 0).UTC(), nil
	}
	return time.Now().UTC().Truncate(time.Second), nil
}

// zipHash is the SHA-256 of the module's source archive in the module
// cache — the file go.sum's h1 hash is computed over the contents of —
// or "" when the cache doesn't hold it.
func zipHash(cache string, m thirdparty.Module) string {
	b, err := os.ReadFile(filepath.Join(cache, "cache", "download", escape(m.Path), "@v", m.Version+".zip"))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// escape writes a module path as the module cache does: an upper-case
// letter becomes "!" and the letter in lower case.
func escape(path string) string {
	var b strings.Builder
	for _, r := range path {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// licenseID names a license text by its SPDX identifier (or an SPDX
// expression), "" when it isn't one of the licenses PromptGate's
// dependencies use.
func licenseID(text string) string {
	t := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	apache := strings.Contains(t, "apache license") && strings.Contains(t, "version 2.0")
	mit := strings.Contains(t, "permission is hereby granted, free of charge")
	switch {
	case apache && mit: // go.yaml.in/yaml/v3: parts under each
		return "MIT AND Apache-2.0"
	case apache:
		return "Apache-2.0"
	case mit:
		return "MIT"
	case strings.Contains(t, "this software is provided 'as-is'") && strings.Contains(t, "altered source versions must be plainly marked"):
		return "Zlib"
	case strings.Contains(t, "redistribution and use in source and binary forms"):
		if strings.Contains(t, "neither the name") || strings.Contains(t, "may be used to endorse or promote") {
			return "BSD-3-Clause"
		}
		return "BSD-2-Clause"
	case strings.Contains(t, "permission to use, copy, modify, and/or distribute this software"):
		return "ISC"
	case strings.Contains(t, "mozilla public license") && strings.Contains(t, "2.0"):
		return "MPL-2.0"
	}
	return ""
}
