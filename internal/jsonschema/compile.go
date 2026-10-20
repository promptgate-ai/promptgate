// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package jsonschema validates JSON documents against JSON Schema
// (draft 2020-12), restricted to the keywords structured LLM output and
// request validation use. Schemas are compiled once; a keyword this
// package doesn't implement is an error at compile time, never silently
// ignored.
package jsonschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Schema is a compiled schema.
type Schema struct {
	root *node
}

// node is one compiled (sub)schema. Nil pointers and empty slices mean
// the keyword is absent.
type node struct {
	always   *bool // boolean schema: true accepts everything, false nothing
	ref      string
	target   *node // resolved $ref
	types    []string
	enum     []any
	constant *any

	properties map[string]*node
	patterns   []patternNode
	additional *node
	required   []string
	minProps   *int
	maxProps   *int

	items    *node
	prefix   []*node
	minItems *int
	maxItems *int
	unique   bool

	minLen  *int
	maxLen  *int
	pattern *regexp.Regexp
	format  string

	minimum, maximum, exclMin, exclMax, multipleOf *float64

	allOf, anyOf, oneOf []*node
	not                 *node
}

type patternNode struct {
	re *regexp.Regexp
	n  *node
}

// annotations carry no validation and are accepted anywhere.
var annotations = []string{"$schema", "$id", "$comment", "$anchor", "title", "description", "default",
	"examples", "deprecated", "readOnly", "writeOnly", "contentMediaType", "contentEncoding"}

// Compile parses and compiles a schema document.
func Compile(doc []byte) (*Schema, error) {
	v, err := decode(doc)
	if err != nil {
		return nil, fmt.Errorf("schema is not valid JSON: %w", err)
	}
	c := &compiler{root: v, defs: map[string]*node{}}
	root, err := c.compile(v, "#")
	if err != nil {
		return nil, err
	}
	for _, n := range c.refs {
		t, err := c.resolve(n.ref)
		if err != nil {
			return nil, err
		}
		n.target = t
	}
	return &Schema{root: root}, nil
}

// Properties lists the top-level properties the schema declares, sorted.
func (s *Schema) Properties() []string {
	names := make([]string, 0, len(s.root.properties))
	for k := range s.root.properties {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

// decode reads JSON with numbers kept exact.
func decode(doc []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data after the document")
	}
	return v, nil
}

type compiler struct {
	root any
	defs map[string]*node // compiled by JSON pointer
	refs []*node
}

func (c *compiler) compile(v any, at string) (*node, error) {
	if n, ok := c.defs[at]; ok {
		return n, nil
	}
	n := &node{}
	c.defs[at] = n
	switch s := v.(type) {
	case bool:
		n.always = &s
		return n, nil
	case map[string]any:
		for k := range s {
			if _, known := keywords[k]; !known && !slices.Contains(annotations, k) && k != "$defs" && k != "definitions" {
				return nil, fmt.Errorf("%s: keyword %q is not supported", at, k)
			}
		}
		for _, k := range sortedKeys(s) {
			if kw, ok := keywords[k]; ok {
				if err := kw(c, n, s[k], at+"/"+escape(k)); err != nil {
					return nil, err
				}
			}
		}
		for _, defs := range []string{"$defs", "definitions"} {
			if d, ok := s[defs].(map[string]any); ok {
				for name, sub := range d {
					if _, err := c.compile(sub, at+"/"+defs+"/"+escape(name)); err != nil {
						return nil, err
					}
				}
			} else if _, present := s[defs]; present {
				return nil, fmt.Errorf("%s/%s: must be an object", at, defs)
			}
		}
		return n, nil
	}
	return nil, fmt.Errorf("%s: a schema must be an object or a boolean", at)
}

// resolve finds the target of a local $ref ("#", "#/$defs/x", …).
func (c *compiler) resolve(ref string) (*node, error) {
	if n, ok := c.defs[ref]; ok {
		return n, nil
	}
	if !strings.HasPrefix(ref, "#") {
		return nil, fmt.Errorf("$ref %q is not supported: only references within the schema (#/…)", ref)
	}
	if ref != "#" && !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("$ref %q is not supported: use #/$defs/… instead of an anchor", ref)
	}
	v := c.root
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		if ref == "#" {
			break
		}
		if p, err := url.PathUnescape(part); err == nil {
			part = p
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("$ref %q does not point to a schema", ref)
		}
		if v, ok = m[part]; !ok {
			return nil, fmt.Errorf("$ref %q does not point to a schema", ref)
		}
	}
	return c.compile(v, ref)
}

func escape(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1") }

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
