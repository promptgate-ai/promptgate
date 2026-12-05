// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/update"
)

func fixture(t *testing.T, withSig bool) (dist, scripts string) {
	t.Helper()
	dist, scripts = t.TempDir(), t.TempDir()
	write := func(p, body string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dist, "metadata.json"), `{"project_name":"promptgate","tag":"v0.1.0","date":"2026-10-16T12:00:00.5+02:00"}`)
	write(filepath.Join(dist, "build_linux", "promptgate"), "LINUX")
	write(filepath.Join(dist, "build_win", "promptgate.exe"), "WIN")
	write(filepath.Join(dist, "checksums.txt"), "sums")
	write(filepath.Join(dist, "promptgate_0.1.0_amd64.deb"), "DEB")
	write(filepath.Join(dist, "promptgate-0.1.0-1.aarch64.rpm"), "RPM")
	write(filepath.Join(dist, "promptgate_0.1.0_x86_64.apk"), "APK")
	arts := `[
		{"name":"promptgate","path":"` + filepath.ToSlash(filepath.Join(dist, "build_linux", "promptgate")) + `","type":"Binary","goos":"linux","goarch":"amd64"},
		{"name":"promptgate-linux-amd64","path":"` + filepath.ToSlash(filepath.Join(dist, "build_linux", "promptgate")) + `","type":"Binary","goos":"linux","goarch":"amd64"},
		{"name":"promptgate-windows-amd64.exe","path":"` + filepath.ToSlash(filepath.Join(dist, "build_win", "promptgate.exe")) + `","type":"Binary","goos":"windows","goarch":"amd64"},
		{"name":"checksums.txt","path":"` + filepath.ToSlash(filepath.Join(dist, "checksums.txt")) + `","type":"Checksum"},
		{"name":"promptgate_0.1.0_amd64.deb","path":"` + filepath.ToSlash(filepath.Join(dist, "promptgate_0.1.0_amd64.deb")) + `","type":"Linux Package","goos":"linux","goarch":"amd64"},
		{"name":"promptgate-0.1.0-1.aarch64.rpm","path":"` + filepath.ToSlash(filepath.Join(dist, "promptgate-0.1.0-1.aarch64.rpm")) + `","type":"Linux Package","goos":"linux","goarch":"arm64"},
		{"name":"promptgate_0.1.0_x86_64.apk","path":"` + filepath.ToSlash(filepath.Join(dist, "promptgate_0.1.0_x86_64.apk")) + `","type":"Linux Package","goos":"linux","goarch":"amd64"}`
	if withSig {
		write(filepath.Join(dist, "checksums.txt.sig"), "sig")
		arts += `,{"name":"checksums.txt.sig","path":"` + filepath.ToSlash(filepath.Join(dist, "checksums.txt.sig")) + `","type":"Signature"}`
	}
	write(filepath.Join(dist, "artifacts.json"), arts+"]")
	write(filepath.Join(scripts, "install.sh"), "#!/bin/sh")
	write(filepath.Join(scripts, "install.ps1"), "# ps")
	return dist, scripts
}

func TestLayout(t *testing.T) {
	dist, scripts := fixture(t, true)
	out := filepath.Join(t.TempDir(), "publish")
	sbom := filepath.Join(t.TempDir(), "promptgate.cdx.json")
	if err := os.WriteFile(sbom, []byte(`{"bomFormat":"CycloneDX"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	notes := writeFile(t, "- version: v0.1.0\n  date: 2026-10-16\n  title: First.\n  items: [a proxy]\n")
	if err := run([]string{"-dist", dist, "-out", out, "-scripts", scripts, "-base", "https://cdn.test/", "-extra", sbom, "-notes", notes}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"install.sh", "install.ps1", "version.json", "releases.json", "v0.1.0/promptgate.cdx.json", "latest/promptgate.cdx.json",
		"v0.1.0/promptgate-linux-amd64", "v0.1.0/promptgate-windows-amd64.exe", "v0.1.0/checksums.txt", "v0.1.0/checksums.txt.sig",
		"latest/promptgate-linux-amd64", "latest/checksums.txt.sig",
		"v0.1.0/promptgate_0.1.0_amd64.deb", "v0.1.0/promptgate-0.1.0-1.aarch64.rpm", "v0.1.0/promptgate_0.1.0_x86_64.apk",
		"latest/promptgate_amd64.deb", "latest/promptgate.aarch64.rpm", "latest/promptgate_x86_64.apk"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(out, "latest", "promptgate-windows-amd64.exe")); string(b) != "WIN" {
		t.Errorf("windows binary content = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "latest", "promptgate.aarch64.rpm")); string(b) != "RPM" {
		t.Errorf("rpm content = %q", b)
	}
	if _, err := os.Stat(filepath.Join(out, "latest", "promptgate_0.1.0_amd64.deb")); err == nil {
		t.Error("latest/ holds packages only under their names without the version")
	}
	if _, err := os.Stat(filepath.Join(out, "latest", "promptgate")); err == nil {
		t.Error("the unrenamed build binary must not be published")
	}
	var m update.Manifest
	raw, _ := os.ReadFile(filepath.Join(out, "version.json"))
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "v0.1.0" || m.Name != "promptgate" || m.ReleasedAt.Second() != 0 || m.ReleasedAt.Nanosecond() != 0 {
		t.Errorf("manifest header = %+v", m)
	}
	if m.Platforms["linux/amd64"] != "https://cdn.test/v0.1.0/promptgate-linux-amd64" ||
		m.Latest["windows/amd64"] != "https://cdn.test/latest/promptgate-windows-amd64.exe" ||
		m.Checksums != "https://cdn.test/v0.1.0/checksums.txt" || m.Latest["signature"] != "https://cdn.test/latest/checksums.txt.sig" {
		t.Errorf("urls = %+v", m)
	}
	if m.Headline != "First." {
		t.Errorf("headline = %q, want the title", m.Headline)
	}
	if m.Install != "curl -fsSL https://cdn.test/install.sh | sh" {
		t.Errorf("install = %q", m.Install)
	}
}

func TestLayoutErrors(t *testing.T) {
	dist, scripts := fixture(t, false)
	if err := run([]string{"-dist", dist, "-out", t.TempDir(), "-scripts", scripts}); err == nil {
		t.Error("missing signature must fail")
	}
	dist, _ = fixture(t, true)
	if err := run([]string{"-dist", dist, "-out", t.TempDir(), "-scripts", t.TempDir()}); err == nil {
		t.Error("missing install scripts must fail")
	}
	if err := run([]string{"-dist", t.TempDir()}); err == nil {
		t.Error("missing metadata must fail")
	}
	if err := run([]string{"-nope"}); err == nil {
		t.Error("bad flag must fail")
	}
}
