// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/tools/internal/thirdparty"
)

// input is what the SBOM is built from.
type input struct {
	version, goVersion string
	when               time.Time
	mods               []mod
}

type mod struct {
	thirdparty.Module
	license, zipSHA string
}

// The CycloneDX 1.6 document, as far as PromptGate fills it.
type (
	bom struct {
		BOMFormat    string       `json:"bomFormat"`
		SpecVersion  string       `json:"specVersion"`
		SerialNumber string       `json:"serialNumber"`
		Version      int          `json:"version"`
		Metadata     metadata     `json:"metadata"`
		Components   []component  `json:"components"`
		Dependencies []dependency `json:"dependencies"`
	}
	metadata struct {
		Timestamp string     `json:"timestamp"`
		Tools     tools      `json:"tools"`
		Component component  `json:"component"`
		Supplier  *orgEntity `json:"supplier,omitempty"`
	}
	tools struct {
		Components []component `json:"components"`
	}
	orgEntity struct {
		Name string   `json:"name"`
		URL  []string `json:"url,omitempty"`
	}
	component struct {
		Type        string      `json:"type"`
		BOMRef      string      `json:"bom-ref,omitempty"`
		Supplier    *orgEntity  `json:"supplier,omitempty"`
		Name        string      `json:"name"`
		Version     string      `json:"version,omitempty"`
		Description string      `json:"description,omitempty"`
		Licenses    []licenseOf `json:"licenses,omitempty"`
		PURL        string      `json:"purl,omitempty"`
		Hashes      []hash      `json:"hashes,omitempty"`
		Properties  []property  `json:"properties,omitempty"`
	}
	licenseOf struct {
		License    *license `json:"license,omitempty"`
		Expression string   `json:"expression,omitempty"`
	}
	license struct {
		ID string `json:"id"`
	}
	hash struct {
		Alg     string `json:"alg"`
		Content string `json:"content"`
	}
	property struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	dependency struct {
		Ref       string   `json:"ref"`
		DependsOn []string `json:"dependsOn"`
	}
)

func licenses(spdx string) []licenseOf {
	if strings.Contains(spdx, " AND ") || strings.Contains(spdx, " OR ") {
		return []licenseOf{{Expression: spdx}}
	}
	return []licenseOf{{License: &license{ID: spdx}}}
}

const akyros = "Akyros Labs LLC"

// build makes the document; the same input gives the same bytes, the
// serial number included.
func build(in input) bom {
	root := component{Type: "application", BOMRef: "pkg:golang/github.com/promptgate-ai/promptgate@v" + in.version,
		Supplier: &orgEntity{Name: akyros, URL: []string{"https://promptgate.dev"}}, Name: "promptgate", Version: in.version,
		Description: "The self-hosted AI gateway as a single binary", Licenses: licenses("BUSL-1.1"),
		PURL: "pkg:golang/github.com/promptgate-ai/promptgate@v" + in.version}
	goVer := strings.TrimPrefix(in.goVersion, "go")
	comps := []component{{Type: "library", BOMRef: "pkg:golang/stdlib@" + goVer, Name: "stdlib", Version: goVer,
		Description: "the Go standard library and runtime the binary is built with", Licenses: licenses("BSD-3-Clause"),
		PURL: "pkg:golang/stdlib@" + goVer}}
	for _, m := range in.mods {
		c := component{Type: "library", BOMRef: "pkg:golang/" + m.Path + "@" + m.Version, Name: m.Path, Version: m.Version,
			Licenses: licenses(m.license), PURL: "pkg:golang/" + m.Path + "@" + m.Version}
		if m.zipSHA != "" {
			c.Hashes = []hash{{Alg: "SHA-256", Content: m.zipSHA}}
		}
		if len(m.Targets) < len(thirdparty.Targets) {
			c.Properties = []property{{Name: "promptgate:targets", Value: strings.Join(m.Targets, ",")}}
		}
		comps = append(comps, c)
	}
	for _, d := range thirdparty.DataSources {
		comps = append(comps, component{Type: "data", BOMRef: "data:" + d.Name, Name: d.Name, Description: d.Use, Licenses: licenses(d.SPDX)})
	}
	for _, f := range thirdparty.Fonts {
		comps = append(comps, component{Type: "file", BOMRef: "font:" + f.Name, Name: f.Name, Description: f.Use, Licenses: licenses("OFL-1.1")})
	}
	refs := make([]string, len(comps))
	h := sha256.New()
	fmt.Fprintln(h, root.BOMRef, in.goVersion)
	for i, c := range comps {
		refs[i] = c.BOMRef
		fmt.Fprintln(h, c.BOMRef, c.Hashes)
	}
	sum := h.Sum(nil)
	sum[6], sum[8] = sum[6]&0x0f|0x50, sum[8]&0x3f|0x80 // a name-based (v5-style) UUID
	serial := fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
	return bom{BOMFormat: "CycloneDX", SpecVersion: "1.6", SerialNumber: serial, Version: 1,
		Metadata: metadata{Timestamp: in.when.UTC().Format(time.RFC3339), Component: root,
			Supplier: &orgEntity{Name: akyros, URL: []string{"https://promptgate.dev"}},
			Tools:    tools{Components: []component{{Type: "application", Name: "gensbom", Supplier: &orgEntity{Name: akyros}}}}},
		Components:   comps,
		Dependencies: []dependency{{Ref: root.BOMRef, DependsOn: refs}},
	}
}
