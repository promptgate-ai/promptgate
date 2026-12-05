// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command releaselayout assembles the install.promptgate.dev bucket
// contents for one GoReleaser build:
//
//	<out>/<tag>/promptgate-<os>-<arch>[.exe], checksums.txt, checksums.txt.sig,
//	            the Linux packages (.deb, .rpm, .apk) and the -extra files
//	            (promptgate.cdx.json, the SBOM)
//	<out>/latest/   (same files; packages under names without the version,
//	                 e.g. promptgate_amd64.deb, so links to them never change)
//	<out>/version.json  (with the headline from docs/releases.yaml)
//	<out>/releases.json (docs/releases.yaml, for promptgate.dev)
//	<out>/install.sh, <out>/install.ps1
//
//	go run ./tools/releaselayout -dist dist -out dist/publish
//
// scripts/publish-r2.sh uploads the result; nothing here touches the network.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/update"
)

type metadata struct {
	ProjectName string    `json:"project_name"`
	Tag         string    `json:"tag"`
	Date        time.Time `json:"date"`
}

type artifact struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Type   string `json:"type"`
	Goos   string `json:"goos"`
	Goarch string `json:"goarch"`
}

type options struct {
	dist, out, base, repo, scripts, notes string
	extra                                 []string // more files for the version folder, e.g. the SBOM
}

func layout(o options) (*update.Manifest, error) {
	var meta metadata
	if err := readJSON(filepath.Join(o.dist, "metadata.json"), &meta); err != nil {
		return nil, err
	}
	var arts []artifact
	if err := readJSON(filepath.Join(o.dist, "artifacts.json"), &arts); err != nil {
		return nil, err
	}
	base := strings.TrimRight(o.base, "/")
	m := &update.Manifest{
		Name: meta.ProjectName, Version: meta.Tag, ReleasedAt: meta.Date.UTC().Truncate(time.Second), Repo: o.repo,
		Install:   "curl -fsSL " + base + "/install.sh | sh",
		Platforms: map[string]string{}, Latest: map[string]string{},
	}
	files := map[string]string{}  // published name → local path
	latest := map[string]string{} // name in latest/ where it differs
	prefix := meta.ProjectName + "-"
	for _, a := range arts {
		switch {
		case a.Type == "Binary" && strings.HasPrefix(a.Name, prefix) && a.Goos != "":
			files[a.Name] = a.Path
			m.Platforms[a.Goos+"/"+a.Goarch] = base + "/" + meta.Tag + "/" + a.Name
			m.Latest[a.Goos+"/"+a.Goarch] = base + "/latest/" + a.Name
		case a.Type == "Checksum" || a.Type == "Signature":
			files[a.Name] = a.Path
		case a.Type == "Linux Package":
			name := packageAlias(meta.ProjectName, a)
			if name == "" {
				return nil, fmt.Errorf("unknown package %s", a.Name)
			}
			files[a.Name], latest[a.Name] = a.Path, name
		}
	}
	for _, e := range o.extra {
		files[filepath.Base(e)] = e
	}
	if len(m.Platforms) == 0 || files["checksums.txt"] == "" || files["checksums.txt.sig"] == "" {
		return nil, errors.New("dist lacks binaries, checksums.txt or checksums.txt.sig")
	}
	m.Checksums, m.Signature = base+"/"+meta.Tag+"/checksums.txt", base+"/"+meta.Tag+"/checksums.txt.sig"
	m.Latest["checksums"], m.Latest["signature"] = base+"/latest/checksums.txt", base+"/latest/checksums.txt.sig"

	for _, dir := range []string{meta.Tag, "latest"} {
		for name, src := range files {
			if alias, ok := latest[name]; ok && dir == "latest" {
				name = alias
			}
			if err := copyFile(src, filepath.Join(o.out, dir, name)); err != nil {
				return nil, err
			}
		}
	}
	for _, script := range []string{"install.sh", "install.ps1"} {
		if err := copyFile(filepath.Join(o.scripts, script), filepath.Join(o.out, script)); err != nil {
			return nil, err
		}
	}
	headline, err := writeNotes(o.notes, o.out, meta.Tag)
	if err != nil {
		return nil, err
	}
	m.Headline = headline
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return m, os.WriteFile(filepath.Join(o.out, "version.json"), append(raw, '\n'), 0o644)
}

// packageAlias names a Linux package in latest/ without its version:
// <project>_<arch>.deb, <project>.<arch>.rpm, <project>_<arch>.apk, with
// each format's own name for the architecture. "" for anything else.
func packageAlias(project string, a artifact) string {
	rpmArch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[a.Goarch]
	switch {
	case strings.HasSuffix(a.Name, ".deb") && (a.Goarch == "amd64" || a.Goarch == "arm64"):
		return project + "_" + a.Goarch + ".deb"
	case strings.HasSuffix(a.Name, ".rpm") && rpmArch != "":
		return project + "." + rpmArch + ".rpm"
	case strings.HasSuffix(a.Name, ".apk") && rpmArch != "":
		return project + "_" + rpmArch + ".apk"
	}
	return ""
}

func readJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func run(args []string) error {
	fs := flag.NewFlagSet("releaselayout", flag.ContinueOnError)
	var o options
	fs.StringVar(&o.dist, "dist", "dist", "GoReleaser dist directory")
	fs.StringVar(&o.out, "out", "dist/publish", "output directory (bucket root)")
	fs.StringVar(&o.base, "base", "https://install.promptgate.dev", "public base URL of the bucket")
	fs.StringVar(&o.repo, "repo", "https://github.com/promptgate-ai/promptgate", "repository URL")
	fs.StringVar(&o.scripts, "scripts", "scripts", "directory holding install.sh and install.ps1")
	fs.StringVar(&o.notes, "notes", "docs/releases.yaml", "release notes for promptgate.dev")
	extra := fs.String("extra", "", "comma-separated files to publish next to the binaries (the SBOM)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *extra != "" {
		o.extra = strings.Split(*extra, ",")
	}
	_, err := layout(o)
	return err
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "releaselayout:", err)
		os.Exit(1)
	}
}
