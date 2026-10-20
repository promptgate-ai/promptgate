// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonschema

import (
	"errors"
	"strings"
	"testing"
)

const summary = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["title", "priority", "tags"],
  "properties": {
    "title":    {"type": "string", "minLength": 3, "maxLength": 80},
    "priority": {"enum": ["low", "normal", "high"]},
    "score":    {"type": "number", "minimum": 0, "maximum": 1},
    "tags":     {"type": "array", "items": {"$ref": "#/$defs/tag"}, "uniqueItems": true, "maxItems": 5},
    "due":      {"type": ["string", "null"], "format": "date"},
    "owner":    {"$ref": "#/$defs/person"}
  },
  "$defs": {
    "tag":    {"type": "string", "pattern": "^[a-z-]+$"},
    "person": {"type": "object", "required": ["email"], "properties": {
      "email": {"type": "string", "format": "email"},
      "manager": {"$ref": "#/$defs/person"}
    }}
  }
}`

func mustCompile(t testing.TB, s string) *Schema {
	t.Helper()
	sc, err := Compile([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func TestValidateReportsPaths(t *testing.T) {
	s := mustCompile(t, summary)
	ok := `{"title":"Login fails","priority":"high","tags":["auth","login"],"due":null,
		"owner":{"email":"a@example.com","manager":{"email":"b@example.com"}}}`
	if err := s.Validate([]byte(ok)); err != nil {
		t.Fatalf("valid document: %v", err)
	}
	bad := `{"title":"No","priority":"urgent","tags":["auth","auth","Bad"],"score":2,"due":"tomorrow",
		"owner":{"manager":{"email":"nope"}},"extra":true}`
	err := s.Validate([]byte(bad))
	var se *Error
	if !errors.As(err, &se) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{
		"/: property extra is not allowed", "/title: must be at least 3 characters",
		`/priority: must be one of ["low","normal","high"]`, "/score: must be at most 1",
		"/tags/2: does not match ^[a-z-]+$", "/tags: items 0 and 1 are equal",
		"/due: is not a valid date", "/owner: email is required", "/owner/manager/email: is not a valid email",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in\n%s", want, strings.Join(se.Problems, "\n"))
		}
	}
	if err := s.Validate([]byte(`{"title": `)); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("broken JSON: %v", err)
	}
}

func TestCompileRejectsWhatItCannotCheck(t *testing.T) {
	for name, schema := range map[string]string{
		"if/then":       `{"if": {"type": "string"}, "then": {"minLength": 1}}`,
		"unevaluated":   `{"unevaluatedProperties": false}`,
		"dependent":     `{"dependentRequired": {"a": ["b"]}}`,
		"contains":      `{"contains": {"type": "string"}}`,
		"remote ref":    `{"$ref": "https://example.com/schema.json"}`,
		"anchor ref":    `{"$ref": "#node"}`,
		"missing ref":   `{"$ref": "#/$defs/nope"}`,
		"look-ahead":    `{"pattern": "^(?=a)"}`,
		"unknown fmt":   `{"format": "hostname"}`,
		"typo":          `{"properties": {"a": {"tpye": "string"}}}`,
		"bad type":      `{"type": "text"}`,
		"old items":     `{"items": [{"type": "string"}]}`,
		"multipleOf 0":  `{"multipleOf": 0}`,
		"negative min":  `{"minLength": -1}`,
		"not a schema":  `[1, 2]`,
		"trailing data": `{} {}`,
	} {
		if _, err := Compile([]byte(schema)); err == nil {
			t.Errorf("%s: compiled", name)
		}
	}
	if _, err := Compile([]byte(`{"title": "x", "description": "y", "examples": [1], "$comment": "z", "default": 3}`)); err != nil {
		t.Errorf("annotations: %v", err)
	}
}

func TestProblemsAreBounded(t *testing.T) {
	s := mustCompile(t, `{"type": "array", "items": {"type": "string"}}`)
	err := s.Validate([]byte("[" + strings.Repeat("1,", 999) + "1]"))
	var se *Error
	if !errors.As(err, &se) || len(se.Problems) != maxProblems {
		t.Errorf("problems: %v", err)
	}
}

func TestRecursiveRefTerminates(t *testing.T) {
	s := mustCompile(t, `{"$ref": "#"}`) // refers to itself, validates nothing
	if err := s.Validate([]byte(`{"a": 1}`)); err == nil || !strings.Contains(err.Error(), "too deep") {
		t.Errorf("self reference: %v", err)
	}
	tree := mustCompile(t, `{"type": "object", "properties": {"child": {"$ref": "#"}}}`)
	if err := tree.Validate([]byte(`{"child": {"child": {"child": 5}}}`)); err == nil {
		t.Error("a nested non-object must fail")
	}
}

func FuzzValidate(f *testing.F) {
	s := mustCompile(f, summary)
	for _, d := range []string{`{}`, `{"tags":[1,1]}`, `[]`, `null`, `{"owner":{"manager":{"manager":{}}}}`} {
		f.Add(d)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		_ = s.Validate([]byte(doc)) // must not panic
	})
}

func FuzzCompile(f *testing.F) {
	for _, d := range []string{summary, `true`, `{"$ref":"#"}`, `{"anyOf":[{"$ref":"#/$defs/a"}],"$defs":{"a":{"not":{"$ref":"#"}}}}`} {
		f.Add(d, `{"a":[1,"x",null]}`)
	}
	f.Fuzz(func(t *testing.T, schema, doc string) {
		if s, err := Compile([]byte(schema)); err == nil {
			_ = s.Validate([]byte(doc))
		}
	})
}

func BenchmarkValidate(b *testing.B) {
	s := mustCompile(b, summary)
	doc := []byte(`{"title":"Login fails after the password reset","priority":"high","tags":["auth","login","web"],
		"score":0.8,"due":"2026-10-21","owner":{"email":"a@example.com","manager":{"email":"b@example.com"}}}`)
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		if err := s.Validate(doc); err != nil {
			b.Fatal(err)
		}
	}
}
