// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command genapiref writes the Management API reference pages from the
// tools the API serves — their arguments and output schemas — so the
// docs can't drift from the API. CI runs it with -check.
package main

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
)

func main() {
	check := flag.Bool("check", false, "fail if the pages are out of date instead of writing them")
	flag.Parse()
	pages := map[string][]byte{
		"docs/management-api-resources.md": page(false),
		"docs/management-api-actions.md":   page(true),
	}
	for _, path := range slices.Sorted(func(yield func(string) bool) {
		for p := range pages {
			if !yield(p) {
				return
			}
		}
	}) {
		want := pages[path]
		if *check {
			have, _ := os.ReadFile(path)
			if !bytes.Equal(bytes.ReplaceAll(have, []byte("\r\n"), []byte("\n")), want) {
				fail(errors.New(path + " is out of date: run go run ./tools/genapiref"))
			}
			continue
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			fail(err)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "genapiref:", err)
	os.Exit(1)
}

const base = config.DefaultManagementMount + "/v1"

func page(write bool) []byte {
	var b strings.Builder
	if write {
		b.WriteString("# Management API: actions\n\n" +
			"Changes, each a `POST` with a JSON object of arguments, for keys with `control: write`. They go\n" +
			"through the same checked path as the web UI — validated, backed up, reloaded — and into the\n" +
			"[audit trail](audit.md) as `api:<key>`. Send `If-Match` with the `ETag` of an earlier `GET` to\n" +
			"refuse the change if someone else changed the configuration meanwhile (`412`).\n\n")
	} else {
		b.WriteString("# Management API: resources\n\n" +
			"What `GET` answers, for keys with `control: read` or `write`. Parameters go in the query string;\n" +
			"unknown or repeated ones are refused.\n\n")
	}
	b.WriteString("Generated from the tools the API serves (`go run ./tools/genapiref`). Keys, pages and errors:\n" +
		"[Management API](management-api.md). The same description as OpenAPI 3.1: `GET " + base + "/openapi.json`.\n")
	for _, d := range control.Defs() {
		if d.Write != write {
			continue
		}
		path := strings.ReplaceAll(d.Name, "_", "-")
		method := "GET"
		if write {
			method = "POST"
		}
		fmt.Fprintf(&b, "\n## %s\n\n`%s %s/%s` — %s\n", path, method, base, path, d.Description)
		args := props(d.Schema)
		if len(args) > 0 {
			name := "parameter"
			if write {
				name = "argument"
			}
			fmt.Fprintf(&b, "\n| %s | type | |\n|---|---|---|\n", name)
			for _, f := range args {
				fmt.Fprintf(&b, "| `%s` | %s | %s |\n", f.name, f.typ, note(f, false))
			}
		}
		fmt.Fprintf(&b, "\n| answer | type | |\n|---|---|---|\n")
		for _, f := range flatten("", d.Output) {
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", f.name, f.typ, note(f, true))
		}
	}
	return []byte(b.String())
}

// note says whether an answer field is always there or an argument
// required, with the schema's description.
func note(f field, answer bool) string {
	var parts []string
	switch {
	case answer && f.required:
		parts = append(parts, "always")
	case answer:
		parts = append(parts, "when set")
	case f.required:
		parts = append(parts, "required")
	}
	if f.desc != "" {
		parts = append(parts, f.desc)
	}
	return strings.Join(parts, " · ")
}

type field struct {
	name, typ, desc string
	required        bool
}

type schema struct {
	Type        any                       `json:"type"`
	Format      string                    `json:"format"`
	Enum        []any                     `json:"enum"`
	Description string                    `json:"description"`
	Properties  map[string]jsontext.Value `json:"properties"`
	Required    []string                  `json:"required"`
	Items       jsontext.Value            `json:"items"`
	Minimum     *float64                  `json:"minimum"`
	Maximum     *float64                  `json:"maximum"`
}

func parse(v jsontext.Value) schema {
	var s schema
	_ = json.Unmarshal(v, &s)
	return s
}

// props lists an object schema's properties, one level.
func props(v jsontext.Value) []field {
	s := parse(v)
	var out []field
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range s.Properties {
			if !yield(n) {
				return
			}
		}
	}) {
		p := parse(s.Properties[name])
		out = append(out, field{name, typeOf(p), p.Description, slices.Contains(s.Required, name)})
	}
	return out
}

// flatten lists an output schema's fields, nested ones as a.b and
// arrays of objects as a[].b.
func flatten(prefix string, v jsontext.Value) []field {
	var out []field
	for _, f := range props(v) {
		p := parse(parse(v).Properties[f.name])
		f.name = prefix + f.name
		out = append(out, f)
		switch {
		case len(p.Properties) > 0:
			out = append(out, flatten(f.name+".", parse(v).Properties[strings.TrimPrefix(f.name, prefix)])...)
		case p.Items != nil && len(parse(p.Items).Properties) > 0:
			out = append(out, flatten(f.name+"[].", p.Items)...)
		}
	}
	return out
}

func typeOf(s schema) string {
	t := ""
	switch v := s.Type.(type) {
	case string:
		t = v
	case []any:
		var ts []string
		for _, x := range v {
			ts = append(ts, fmt.Sprint(x))
		}
		t = strings.Join(ts, " or ")
	}
	switch {
	case len(s.Enum) > 0:
		var es []string
		for _, e := range s.Enum {
			es = append(es, fmt.Sprintf("`%v`", e))
		}
		return strings.Join(es, ", ")
	case s.Format == "date-time":
		return "time (RFC 3339)"
	case t == "array":
		if it := parse(s.Items); len(it.Properties) == 0 {
			return "list of " + typeOf(it) + "s"
		}
		return "list of objects"
	case t == "":
		return "any"
	}
	if s.Minimum != nil || s.Maximum != nil {
		lo, hi := "", ""
		if s.Minimum != nil {
			lo = fmt.Sprint(*s.Minimum)
		}
		if s.Maximum != nil {
			hi = fmt.Sprint(*s.Maximum)
		}
		return fmt.Sprintf("%s (%s–%s)", t, lo, hi)
	}
	return t
}
