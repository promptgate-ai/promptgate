// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonschema

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxProblems bounds the report for badly wrong documents.
const maxProblems = 20

// Error lists where a document breaks the schema, e.g.
// "/items/0/name: must be a string".
type Error struct{ Problems []string }

func (e *Error) Error() string { return strings.Join(e.Problems, "; ") }

// Validate checks a JSON document. A document that isn't JSON is an
// error too.
func (s *Schema) Validate(doc []byte) error {
	v, err := decode(doc)
	if err != nil {
		return &Error{Problems: []string{"not valid JSON: " + err.Error()}}
	}
	return s.ValidateValue(v)
}

// ValidateValue checks a decoded value; numbers must be json.Number.
func (s *Schema) ValidateValue(v any) error {
	var r report
	r.check(s.root, v)
	if len(r.problems) == 0 {
		return nil
	}
	slices.Sort(r.problems) // objects are walked in map order
	return &Error{Problems: r.problems}
}

// report collects problems; path is the current location as JSON
// pointer segments, joined only when a problem is reported.
type report struct {
	problems []string
	path     []string
	depth    int
}

func (r *report) add(format string, args ...any) {
	if len(r.problems) < maxProblems {
		r.problems = append(r.problems, "/"+strings.Join(r.path, "/")+": "+fmt.Sprintf(format, args...))
	}
}

// at checks v under one more path segment.
func (r *report) at(seg string, n *node, v any) {
	r.path = append(r.path, seg)
	r.check(n, v)
	r.path = r.path[:len(r.path)-1]
}

// valid runs n on v in a scratch report: for anyOf, oneOf and not.
func (r *report) valid(n *node, v any) bool {
	sub := report{depth: r.depth}
	sub.check(n, v)
	return len(sub.problems) == 0
}

func (r *report) check(n *node, v any) {
	if r.depth > 256 {
		r.add("schema nesting too deep")
		return
	}
	r.depth++
	defer func() { r.depth-- }()
	if n.always != nil {
		if !*n.always {
			r.add("no value is allowed here")
		}
		return
	}
	if n.target != nil {
		r.check(n.target, v)
	}
	if len(n.types) > 0 && !hasType(n.types, v) {
		r.add("must be %s", strings.Join(n.types, " or "))
		return
	}
	if n.enum != nil && !contains(n.enum, v) {
		r.add("must be one of %s", compact(n.enum))
	}
	if n.constant != nil && !equal(*n.constant, v) {
		r.add("must be %s", compact(*n.constant))
	}
	switch x := v.(type) {
	case map[string]any:
		r.object(n, x)
	case []any:
		r.array(n, x)
	case string:
		r.str(n, x)
	case json.Number:
		r.number(n, x)
	}
	for _, sub := range n.allOf {
		r.check(sub, v)
	}
	if len(n.anyOf) > 0 && !r.anyValid(n.anyOf, v) {
		r.add("matches none of the allowed shapes (anyOf)")
	}
	if len(n.oneOf) > 0 {
		if k := r.countValid(n.oneOf, v); k != 1 {
			r.add("must match exactly one shape (oneOf), matches %d", k)
		}
	}
	if n.not != nil && r.valid(n.not, v) {
		r.add("matches a shape that is not allowed (not)")
	}
}

func (r *report) anyValid(list []*node, v any) bool {
	for _, sub := range list {
		if r.valid(sub, v) {
			return true
		}
	}
	return false
}

func (r *report) countValid(list []*node, v any) int {
	k := 0
	for _, sub := range list {
		if r.valid(sub, v) {
			k++
		}
	}
	return k
}

func (r *report) object(n *node, m map[string]any) {
	for _, req := range n.required {
		if _, ok := m[req]; !ok {
			r.add("%s is required", req)
		}
	}
	if n.minProps != nil && len(m) < *n.minProps {
		r.add("needs at least %d properties", *n.minProps)
	}
	if n.maxProps != nil && len(m) > *n.maxProps {
		r.add("allows at most %d properties", *n.maxProps)
	}
	for k, v := range m {
		p, matched := n.properties[k]
		if matched {
			r.at(escape(k), p, v)
		}
		for _, pn := range n.patterns {
			if pn.re.MatchString(k) {
				matched = true
				r.at(escape(k), pn.n, v)
			}
		}
		if !matched && n.additional != nil {
			if f := n.additional.always; f != nil && !*f {
				r.add("property %s is not allowed", k)
				continue
			}
			r.at(escape(k), n.additional, v)
		}
	}
}

func (r *report) array(n *node, a []any) {
	if n.minItems != nil && len(a) < *n.minItems {
		r.add("needs at least %d items", *n.minItems)
	}
	if n.maxItems != nil && len(a) > *n.maxItems {
		r.add("allows at most %d items", *n.maxItems)
	}
	for i, item := range a {
		switch {
		case i < len(n.prefix):
			r.at(strconv.Itoa(i), n.prefix[i], item)
		case n.items != nil:
			r.at(strconv.Itoa(i), n.items, item)
		}
	}
	if n.unique {
		for i := range a {
			for j := i + 1; j < len(a); j++ {
				if equal(a[i], a[j]) {
					r.add("items %d and %d are equal; items must be unique", i, j)
					return
				}
			}
		}
	}
}

func (r *report) str(n *node, s string) {
	length := utf8.RuneCountInString(s)
	if n.minLen != nil && length < *n.minLen {
		r.add("must be at least %d characters", *n.minLen)
	}
	if n.maxLen != nil && length > *n.maxLen {
		r.add("must be at most %d characters", *n.maxLen)
	}
	if n.pattern != nil && !n.pattern.MatchString(s) {
		r.add("does not match %s", n.pattern)
	}
	if n.format != "" && !formats[n.format](s) {
		r.add("is not a valid %s", n.format)
	}
}

func (r *report) number(n *node, num json.Number) {
	f, err := num.Float64()
	if err != nil && !math.IsInf(f, 0) {
		r.add("is not a number")
		return
	}
	if n.minimum != nil && f < *n.minimum {
		r.add("must be at least %v", *n.minimum)
	}
	if n.maximum != nil && f > *n.maximum {
		r.add("must be at most %v", *n.maximum)
	}
	if n.exclMin != nil && f <= *n.exclMin {
		r.add("must be greater than %v", *n.exclMin)
	}
	if n.exclMax != nil && f >= *n.exclMax {
		r.add("must be less than %v", *n.exclMax)
	}
	if n.multipleOf != nil && !isMultiple(f, *n.multipleOf) {
		r.add("must be a multiple of %v", *n.multipleOf)
	}
}

func isMultiple(f, m float64) bool {
	q := f / m
	if math.IsInf(q, 0) {
		return false
	}
	return math.Abs(q-math.Round(q)) < 1e-9
}

func hasType(types []string, v any) bool {
	for _, t := range types {
		if typeOf(v) == t || t == "number" && typeOf(v) == "integer" {
			return true
		}
	}
	return false
}

// typeOf names v's JSON type; whole numbers (1, 1.0) are integers.
func typeOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case json.Number:
		if f, err := x.Float64(); err == nil && f == math.Trunc(f) {
			return "integer"
		}
		return "number"
	}
	return "unknown"
}

func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
