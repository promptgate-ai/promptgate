// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package thirdparty lists what the promptgate binary contains that
// Akyros Labs didn't write: the Go modules it links on every release
// target, and the data and fonts it embeds. tools/gennotices writes the
// license texts from it, tools/gensbom the SBOM — so both always name
// the same things.
package thirdparty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Data is third-party data embedded in the binary.
type Data struct {
	Name, Use, License, SPDX, URL, Version string
}

// DataSources are the data the binary embeds.
var DataSources = []Data{
	{Name: "gitleaks", Use: "secret detection rules (internal/guard/builtin/secrets.json, via tools/gensecrets)",
		License: "MIT License, Copyright (c) 2019 Zachary Rice", SPDX: "MIT", URL: "https://github.com/gitleaks/gitleaks/blob/master/LICENSE"},
	{Name: "LiteLLM", Use: "model price table (internal/pricing/prices.json, via tools/genpricing)",
		License: "MIT License, Copyright (c) 2023 Berri AI", SPDX: "MIT", URL: "https://github.com/BerriAI/litellm/blob/main/LICENSE"},
}

// Font is a typeface embedded in the web UI.
type Font struct {
	Name, Use, LicenseFile string
}

// Fonts are the typefaces the web UI embeds; the SIL Open Font License
// asks for its full text to ship with them.
var Fonts = []Font{
	{"Space Grotesk", "web UI text (internal/ui/assets/fonts/space-grotesk.woff2)", "internal/ui/licenses/space-grotesk-OFL.txt"},
	{"JetBrains Mono", "web UI code and labels (internal/ui/assets/fonts/jetbrains-mono.woff2)", "internal/ui/licenses/jetbrains-mono-OFL.txt"},
}

// Module is a Go module the binary links.
type Module struct {
	Path, Version, Dir string
	// Targets are the GOOS/GOARCH it is linked on; all of Targets when
	// it is linked everywhere.
	Targets []string
}

// Targets are the platforms releases are built for (.goreleaser.yaml).
// Dependencies differ between them — mousetrap on Windows only, isatty
// not on Linux — and the notices and SBOM cover every binary we ship.
var Targets = [][2]string{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

// Modules lists the non-main modules pkg links on any target, with
// their source directory in the module cache.
func Modules(pkg string) ([]Module, error) {
	seen := map[string]*Module{}
	for _, t := range Targets {
		cmd := exec.Command("go", "list", "-deps", "-f",
			"{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}", pkg)
		cmd.Env = append(os.Environ(), "GOOS="+t[0], "GOARCH="+t[1], "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s/%s: %w", t[0], t[1], err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.SplitN(line, " ", 3)
			if len(f) != 3 {
				continue
			}
			m, ok := seen[f[0]]
			if !ok {
				m = &Module{Path: f[0], Version: f[1], Dir: f[2]}
				seen[f[0]] = m
			}
			if target := t[0] + "/" + t[1]; !contains(m.Targets, target) {
				m.Targets = append(m.Targets, target)
			}
		}
	}
	list := make([]Module, 0, len(seen))
	for _, m := range seen {
		list = append(list, *m)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	return list, nil
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// LicenseText finds a module's license file.
func LicenseText(dir string) (string, error) {
	for _, name := range []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING", "LICENCE", "LICENSE-MIT"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return strings.TrimSpace(string(b)), nil
		}
	}
	return "", errors.New("no license file in " + dir)
}
