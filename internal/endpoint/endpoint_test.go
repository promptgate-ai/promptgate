// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func ptr[T any](v T) *T { return &v }

func ticket() config.Endpoint {
	return config.Endpoint{
		Model:    "claude",
		System:   "You summarise tickets for {{ product }}.",
		Template: "Ticket ({{ priority }}, {{ count }} replies, urgent={{ urgent }}, due {{ due }}):\n{{ body }}",
		Variables: map[string]config.Variable{
			"product":  {Default: "PromptGate"},
			"priority": {Type: config.VarEnum, Values: []string{"low", "normal", "high"}},
			"count":    {Type: config.VarInt, Min: ptr(0.0), Max: ptr(100.0)},
			"urgent":   {Type: config.VarBool, Default: false},
			"due":      {Type: config.VarDate, Required: ptr(false)},
			"body":     {Type: config.VarText, MaxLength: 20},
		},
	}
}

func TestCompileAndRender(t *testing.T) {
	e, err := Compile("summarize", ticket())
	if err != nil {
		t.Fatal(err)
	}
	if e.Messages || !e.Stream || len(e.Version) != 12 {
		t.Fatalf("compiled %+v", e)
	}
	vals, err := e.Values(json.RawMessage(`{"priority":"high","count":"3","urgent":"yes","body":"line 1\nline 2"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := e.System.Render(vals); got != "You summarise tickets for PromptGate." {
		t.Errorf("system %q", got)
	}
	want := "Ticket (high, 3 replies, urgent=true, due ):\nline 1\nline 2"
	if got := e.Template.Render(vals); got != want {
		t.Errorf("template %q, want %q", got, want)
	}
}

func TestValuesReportsEveryProblem(t *testing.T) {
	e, _ := Compile("summarize", ticket())
	_, err := e.Values(json.RawMessage(`{"priority":"urgent","count":101,"urgent":"maybe","due":"20.10.2026","body":"` +
		strings.Repeat("x", 21) + `","extra":1,"another":2}`))
	var ie *InputError
	if !errors.As(err, &ie) {
		t.Fatalf("err = %v", err)
	}
	want := []string{
		"body is longer than 20 characters", "count must be at most 100",
		"due must be a date (2026-10-20) or an RFC 3339 time", "priority must be one of low, normal, high",
		"urgent must be true or false", "another is not a variable of this endpoint", "extra is not a variable of this endpoint",
	}
	if strings.Join(ie.Problems, "|") != strings.Join(want, "|") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(ie.Problems, "\n"), strings.Join(want, "\n"))
	}
	if _, err := e.Values(json.RawMessage(`{"priority":"low","count":1,"body":""}`)); err == nil ||
		!strings.Contains(err.Error(), "body is required") {
		t.Errorf("empty required: %v", err)
	}
	if _, err := e.Values(json.RawMessage(`[1]`)); err == nil {
		t.Error("an array is not a variables object")
	}
	if _, err := e.Values(nil); err == nil || !strings.Contains(err.Error(), "priority is required") {
		t.Errorf("no variables: %v", err)
	}
}

func TestCoerce(t *testing.T) {
	cases := []struct {
		v         config.Variable
		in, want  string
		wantError bool
	}{
		{config.Variable{}, `"one line"`, "one line", false},
		{config.Variable{}, `"two\nlines"`, "", true},
		{config.Variable{}, `42`, "", true},
		{config.Variable{Pattern: `^T-\d+$`}, `"T-12"`, "T-12", false},
		{config.Variable{Pattern: `^T-\d+$`}, `"X"`, "", true},
		{config.Variable{Type: config.VarInt}, `7`, "7", false},
		{config.Variable{Type: config.VarInt}, `"7"`, "7", false},
		{config.Variable{Type: config.VarInt}, `7.5`, "", true},
		{config.Variable{Type: config.VarFloat}, `0.25`, "0.25", false},
		{config.Variable{Type: config.VarFloat}, `"1e400"`, "", true},
		{config.Variable{Type: config.VarBool}, `true`, "true", false},
		{config.Variable{Type: config.VarBool}, `"OFF"`, "false", false},
		{config.Variable{Type: config.VarDate}, `"2026-10-20T10:00:00Z"`, "2026-10-20T10:00:00Z", false},
		{config.Variable{Type: config.VarText, MaxLength: 3}, `"äöü"`, "äöü", false}, // characters, not bytes
	}
	for _, c := range cases {
		v, err := compileVar("v", c.v)
		if err != nil {
			t.Fatal(err)
		}
		got, err := v.Coerce(json.RawMessage(c.in))
		if (err != nil) != c.wantError || got != c.want {
			t.Errorf("%+v %s: got %q, %v", c.v, c.in, got, err)
		}
	}
}

func TestCompileErrors(t *testing.T) {
	cases := map[string]config.Endpoint{
		"unknown placeholder": {Model: "m", Template: "{{ x }}", Variables: map[string]config.Variable{"y": {}}},
		"unused variable":     {Model: "m", Template: "{{ x }}", Variables: map[string]config.Variable{"x": {}, "y": {}}},
		"no template":         {Model: "m", System: "{{ x }}", Variables: map[string]config.Variable{"x": {}}},
		"messages w/o input":  {Model: "m", Template: "Answer briefly."},
		"input in system":     {Model: "m", System: "{{ input }}"},
		"bad pattern":         {Model: "m", Template: "{{ x }}", Variables: map[string]config.Variable{"x": {Pattern: "("}}},
		"bad default":         {Model: "m", Template: "{{ x }}", Variables: map[string]config.Variable{"x": {Type: config.VarInt, Default: "many"}}},
	}
	for name, c := range cases {
		if _, err := Compile("e", c); err == nil {
			t.Errorf("%s: compiled", name)
		}
	}
}

func TestMessagesMode(t *testing.T) {
	e, err := Compile("chat", config.Endpoint{Model: "m", System: "Be brief.", Template: "Q: {{ input }}"})
	if err != nil || !e.Messages {
		t.Fatalf("%v %+v", err, e)
	}
	if got := e.Template.Render([]string{"why?"}); got != "Q: why?" {
		t.Errorf("got %q", got)
	}
	if e, err := Compile("plain", config.Endpoint{Model: "m"}); err != nil || !e.Template.Empty() {
		t.Errorf("an endpoint may have no template: %v", err)
	}
}

func TestVersionTracksConfig(t *testing.T) {
	a, _ := Compile("e", ticket())
	b, _ := Compile("e", ticket())
	changed := ticket()
	changed.System += " Be concise."
	c, _ := Compile("e", changed)
	if a.Version != b.Version || a.Version == c.Version {
		t.Errorf("versions %s %s %s", a.Version, b.Version, c.Version)
	}
}

func TestSet(t *testing.T) {
	s, err := CompileAll(map[string]config.Endpoint{"b": {Model: "m"}, "a": {Model: "m"}}, nil)
	if err != nil || s.Len() != 2 || s.All()[0].Slug != "a" {
		t.Fatalf("%v %+v", err, s)
	}
	if _, ok := s.Get("a"); !ok {
		t.Error("Get")
	}
	if _, err := CompileAll(map[string]config.Endpoint{"x": {Model: "m", Template: "nope"}, "y": {Model: "m", Template: "{{ z }}"}}, nil); err == nil ||
		!strings.Contains(err.Error(), "endpoints.x") || !strings.Contains(err.Error(), "endpoints.y") {
		t.Errorf("all errors at once: %v", err)
	}
	var none *Set
	if _, ok := none.Get("a"); ok || none.Len() != 0 || none.All() != nil {
		t.Error("nil set")
	}
}

func BenchmarkValues(b *testing.B) {
	e, _ := Compile("summarize", ticket())
	in := json.RawMessage(`{"priority":"high","count":3,"urgent":true,"body":"short body"}`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := e.Values(in); err != nil {
			b.Fatal(err)
		}
	}
}

// Values must never panic, and whatever it accepts must be what
// encoding/json reads: same keys, last occurrence wins.
func FuzzValues(f *testing.F) {
	for _, s := range []string{`{}`, `{"priority":"low","count":1,"body":"b"}`, `{"count":"1","count":2}`,
		`{"pri\u006frity":"high","count":0,"body":"x"}`, `[]`, `{"body":null}`, `{"a":`} {
		f.Add(s)
	}
	e, _ := Compile("summarize", ticket())
	f.Fuzz(func(t *testing.T, in string) {
		vals, err := e.Values([]byte(in))
		if err != nil {
			return
		}
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(in), &m) != nil {
			t.Fatalf("accepted invalid JSON %q", in)
		}
		for i, v := range e.Vars {
			if raw, ok := m[v.Name]; ok && string(raw) != "null" {
				want, err := v.Coerce(raw)
				if err != nil || want != vals[i] {
					t.Fatalf("%s: got %q, encoding/json reads %s", v.Name, vals[i], raw)
				}
			}
		}
	})
}
