// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package configschema describes promptgate.yaml as a JSON Schema
// (draft 2020-12). It is built from the types the loader decodes into
// and from the registered guardrails, so it can't drift from what
// `promptgate validate` accepts: unknown keys are refused the same way,
// a guard's actions are the ones it takes. Descriptions are the doc
// comments of those types (docs.json, written by tools/configschema).
//
// Editors use it through yaml-language-server; the config generator on
// promptgate.dev builds its form from it.
package configschema

import (
	_ "embed"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	_ "github.com/promptgate-ai/promptgate/internal/guard/builtin" // registers the guardrails
)

// ID is where the schema of the latest release is published; a
// release's own is at https://schema.promptgate.dev/<tag>/config.json
// (scripts/publish-schema.sh).
const ID = "https://schema.promptgate.dev/config.json"

//go:embed docs.json
var docsJSON []byte

// Generate returns the schema of promptgate.yaml for this build.
func Generate(version string) ([]byte, error) {
	g := &gen{defs: map[string]any{}, docs: map[string]string{}}
	if err := json.Unmarshal(docsJSON, &g.docs); err != nil {
		return nil, err
	}
	root := g.object(reflect.TypeFor[config.Config]())
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	root["$id"] = ID
	root["title"] = "PromptGate configuration (promptgate.yaml)"
	root["description"] = "PromptGate " + version + ". " + g.docs["config.Config"] +
		" Keys are checked strictly: an unknown key is an error, like promptgate validate reports it."
	root["$defs"] = g.defs
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

type gen struct {
	defs map[string]any
	docs map[string]string
}

// key is a type's name as docs.json has it: "config.Server".
func key(t reflect.Type) string {
	pkg := t.PkgPath()
	return pkg[strings.LastIndex(pkg, "/")+1:] + "." + t.Name()
}

// object describes a struct: its yaml fields, nothing else.
func (g *gen) object(t reflect.Type) map[string]any {
	props := map[string]any{}
	g.fields(t, props)
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if d := g.docs[key(t)]; d != "" {
		s["description"] = d
	}
	return s
}

// fields adds t's yaml fields to props; inline structs add theirs.
func (g *gen) fields(t reflect.Type, props map[string]any) {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" {
			continue
		}
		if strings.Contains(opts, "inline") && f.Type.Kind() == reflect.Struct {
			g.fields(f.Type, props)
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		s := g.schema(f.Type)
		if d := g.docs[key(t)+"."+f.Name]; d != "" {
			s = withDescription(s, d)
		}
		props[name] = s
	}
}

// withDescription adds a description next to a schema; a $ref gets it
// as a sibling, which draft 2020-12 allows.
func withDescription(s map[string]any, d string) map[string]any {
	out := make(map[string]any, len(s)+1)
	for k, v := range s {
		out[k] = v
	}
	if _, ok := out["description"]; !ok {
		out["description"] = d
	}
	return out
}
