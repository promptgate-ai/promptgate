// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command configschema writes internal/configschema/docs.json: the doc
// comment of every struct type and field the config file is decoded
// into, keyed "package.Type" and "package.Type.Field". The schema
// (promptgate config schema) takes its descriptions from it, so they
// say what the code says. CI runs it with -check.
//
//	go run ./tools/configschema [-check]
//
// With -out it writes the schema itself instead, for a release (the
// file is published next to the binaries and signed with them):
//
//	go run ./tools/configschema -version 0.13.0 -out sbom/promptgate.schema.json
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/configschema"
)

// The packages whose types the config schema is built from.
var packages = []string{"internal/config", "internal/lists", "internal/guard", "internal/guard/builtin"}

const out = "internal/configschema/docs.json"

func main() {
	check := flag.Bool("check", false, "fail if docs.json is out of date instead of writing it")
	schema := flag.String("out", "", "write the schema to this file instead of docs.json")
	version := flag.String("version", "dev", "the release the schema describes (with -out)")
	flag.Parse()
	if *schema != "" {
		raw, err := configschema.Generate(*version)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(*schema), 0o755)
		}
		if err == nil {
			err = os.WriteFile(*schema, raw, 0o644)
		}
		if err != nil {
			fail(err)
		}
		return
	}
	docs := map[string]string{}
	for _, dir := range packages {
		if err := collect(dir, docs); err != nil {
			fail(err)
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(docs); err != nil {
		fail(err)
	}
	if *check {
		have, _ := os.ReadFile(out)
		if !bytes.Equal(have, buf.Bytes()) {
			fail(fmt.Errorf("%s is out of date: run go run ./tools/configschema", out))
		}
		return
	}
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s (%d entries)\n", out, len(docs))
}

// collect adds the documented struct types and fields of the Go files
// in dir (tests left out).
func collect(dir string, docs map[string]string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	pkg := filepath.Base(dir)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts := spec.(*ast.TypeSpec)
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				doc := ts.Doc
				if doc == nil && len(gen.Specs) == 1 {
					doc = gen.Doc
				}
				put(docs, pkg+"."+ts.Name.Name, doc)
				for _, field := range st.Fields.List {
					for _, name := range field.Names {
						if !name.IsExported() {
							continue
						}
						d := field.Doc
						if d == nil {
							d = field.Comment
						}
						put(docs, pkg+"."+ts.Name.Name+"."+name.Name, d)
					}
				}
			}
		}
	}
	return nil
}

// put stores a comment as one line of text.
func put(docs map[string]string, key string, cg *ast.CommentGroup) {
	if cg == nil {
		return
	}
	text := strings.Join(strings.Fields(cg.Text()), " ")
	if text == "" {
		return
	}
	docs[key] = text
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "configschema:", err)
	os.Exit(1)
}
