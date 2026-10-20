// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonsniff

import (
	"bytes"
	"encoding/json"
	"testing"
	"unicode/utf8"
)

func TestSetIfAbsent(t *testing.T) {
	cases := []struct{ in, key, raw, want string }{
		{`{"model":"m"}`, "temperature", `0.2`, `{"temperature":0.2,"model":"m"}`},
		{` { } `, "a", `true`, ` {"a":true } `},
		{"{\n  \"x\":1}", "y", `"s"`, "{\"y\":\"s\",\n  \"x\":1}"},
		{`{"temperature":1}`, "temperature", `0.2`, `{"temperature":1}`},
		{`{"we\"ird":1}`, `k"ey`, `null`, `{"k\"ey":null,"we\"ird":1}`},
	}
	for _, c := range cases {
		got, changed, err := SetIfAbsent([]byte(c.in), c.key, []byte(c.raw))
		if err != nil || string(got) != c.want || changed != (c.in != c.want) {
			t.Errorf("SetIfAbsent(%s, %s) = %s %v %v, want %s", c.in, c.key, got, changed, err, c.want)
		}
		if !json.Valid(got) {
			t.Errorf("invalid JSON: %s", got)
		}
	}
	if _, _, err := SetIfAbsent([]byte(`[1]`), "a", []byte(`1`)); err == nil {
		t.Error("non-object must fail")
	}
}

func TestPrependToArray(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"messages":[{"role":"user"}]}`, `{"messages":[{"role":"system"},{"role":"user"}]}`},
		{`{"messages":[ ]}`, `{"messages":[{"role":"system"} ]}`},
	}
	for _, c := range cases {
		f, _ := Find([]byte(c.in), "messages")
		got, err := PrependToArray([]byte(c.in), f[0], []byte(`{"role":"system"}`))
		if err != nil || string(got) != c.want {
			t.Errorf("PrependToArray(%s) = %s %v", c.in, got, err)
		}
	}
	doc := []byte(`{"messages":"nope"}`)
	f, _ := Find(doc, "messages", "absent")
	for _, field := range f {
		if _, err := PrependToArray(doc, field, []byte(`1`)); err == nil {
			t.Error("non-array or absent field must fail")
		}
	}
}

func FuzzEditsKeepValidJSON(f *testing.F) {
	for _, s := range []string{`{}`, `{"messages":[]}`, `{"a":1,"messages":[1,2]}`, ` {"model":"x"} `} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		out, _, err := SetIfAbsent(doc, "temperature", []byte(`0.5`))
		if err != nil {
			return
		}
		if !json.Valid(out) {
			t.Fatalf("SetIfAbsent produced invalid JSON from %q: %q", doc, out)
		}
		fields, _ := Find(out, "messages")
		if p, err := PrependToArray(out, fields[0], []byte(`{"role":"system"}`)); err == nil && !json.Valid(p) {
			t.Fatalf("PrependToArray produced invalid JSON from %q: %q", out, p)
		}
		if !bytes.Contains(out, []byte(`"temperature"`)) {
			t.Fatalf("key missing after SetIfAbsent: %q", out)
		}
	})
}

func TestSetAndRemove(t *testing.T) {
	doc := []byte(`{"a":1, "b" : {"x":2},"a":3}`)
	out, err := Set(doc, "a", []byte(`9`))
	if err != nil || string(out) != `{"a":1, "b" : {"x":2},"a":9}` {
		t.Errorf("set present: %s %v", out, err)
	}
	if out, _ := Set(doc, "c", []byte(`true`)); string(out) != `{"c":true,"a":1, "b" : {"x":2},"a":3}` {
		t.Errorf("set absent: %s", out)
	}
	for _, c := range []struct{ in, key, want string }{
		{`{"a":1, "b" : {"x":2},"a":3}`, "a", `{"b" : {"x":2}}`},
		{`{"a":1,"b":2}`, "b", `{"a":1}`},
		{` { "only" : [1,2] } `, "only", `{}`},
		{`{"a":1}`, "zz", `{"a":1}`},
		{`{"v\u0061r":1,"x":2}`, "var", `{"x":2}`},
	} {
		got, err := Remove([]byte(c.in), c.key)
		if err != nil || string(got) != c.want {
			t.Errorf("remove %s from %s: %s %v", c.key, c.in, got, err)
		}
	}
	if _, err := Remove([]byte(`[1]`), "a"); err != ErrNotObject {
		t.Errorf("array: %v", err)
	}
}

// Remove must agree with encoding/json: the result decodes to the input
// without the key.
func FuzzRemove(f *testing.F) {
	for _, s := range []string{`{"a":1,"b":2}`, `{"variables":{"x":1},"a":[1]}`, `{}`, `{"a":1,"a":2}`} {
		f.Add(s, "a")
	}
	f.Fuzz(func(t *testing.T, doc, key string) {
		var in map[string]json.RawMessage
		// encoding/json rewrites invalid UTF-8 in keys, so maps can't compare.
		if !utf8.ValidString(doc) || !utf8.ValidString(key) || json.Unmarshal([]byte(doc), &in) != nil {
			return
		}
		out, err := Remove([]byte(doc), key)
		if err != nil {
			return // stricter than encoding/json on odd input is fine
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("Remove(%q, %q) = %q: %v", doc, key, out, err)
		}
		delete(in, key)
		if len(got) != len(in) {
			t.Fatalf("Remove(%q, %q) = %q", doc, key, out)
		}
		for k := range in {
			if _, ok := got[k]; !ok {
				t.Fatalf("Remove(%q, %q) lost %q", doc, key, k)
			}
		}
	})
}
