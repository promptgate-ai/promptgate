// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonsniff

import (
	"bytes"
	"encoding/json"
	"testing"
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
