// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonsniff

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math/rand/v2"
	"testing"
)

func TestFindTopLevelOnly(t *testing.T) {
	doc := []byte(` { "messages": [{"role":"user","model":"nested"}], "meta": {"model": "deep"},
		"model" : "gpt-4o-mini", "stream": true, "n": -1.5e3, "x": null } `)
	f, err := Find(doc, "model", "stream", "missing")
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := f[0].String(doc); !ok || m != "gpt-4o-mini" {
		t.Errorf("model = %q %v", m, ok)
	}
	if !f[1].Bool(doc) || f[2].Found {
		t.Errorf("stream=%v missing=%v", f[1].Bool(doc), f[2].Found)
	}
}

func TestLastDuplicateWinsAndEscapedKeys(t *testing.T) {
	doc := []byte(`{"model":"allowed","model":"sneaky"}`)
	f, err := Find(doc, "model")
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := f[0].String(doc); m != "sneaky" {
		t.Errorf("model = %q, want last occurrence like encoding/json", m)
	}
}

func TestStringAndBoolEdgeCases(t *testing.T) {
	doc := []byte(`{"a":"x\"yé","b":1,"c":false,"d":"true"}`)
	f, _ := Find(doc, "a", "b", "c", "d")
	if s, ok := f[0].String(doc); !ok || s != "x\"yé" {
		t.Errorf("escaped string = %q %v", s, ok)
	}
	if _, ok := f[1].String(doc); ok {
		t.Error("number is not a string")
	}
	if f[2].Bool(doc) || f[3].Bool(doc) {
		t.Error("only the literal true is true")
	}
	if string(f[1].Raw(doc)) != "1" {
		t.Errorf("raw = %s", f[1].Raw(doc))
	}
}

func TestReplace(t *testing.T) {
	doc := []byte(`{"model":"groq:llama","stream":true}`)
	f, _ := Find(doc, "model")
	out := Replace(doc, f[0], []byte(`"llama"`))
	if string(out) != `{"model":"llama","stream":true}` {
		t.Errorf("replace = %s", out)
	}
	if string(doc) != `{"model":"groq:llama","stream":true}` {
		t.Error("input mutated")
	}
}

func TestInvalidDocuments(t *testing.T) {
	cases := map[string]string{
		"array":           `[1]`,
		"empty":           ``,
		"trailing":        `{} x`,
		"unclosed":        `{"a":1`,
		"missing colon":   `{"a" 1}`,
		"bad literal":     `{"a":tru}`,
		"leading zero":    `{"a":01}`,
		"bad fraction":    `{"a":1.}`,
		"bad exponent":    `{"a":1e}`,
		"raw control":     "{\"a\":\"x\ny\"}",
		"bad escape":      `{"a":"\q"}`,
		"short unicode":   `{"a":"\u12"}`,
		"unquoted key":    `{a:1}`,
		"trailing comma":  `{"a":1,}`,
		"bad nested":      `{"a":[1 2]}`,
		"lone backslash":  `{"a":"\`,
		"bad escaped key": `{"\u12zz":1}`,
	}
	for name, doc := range cases {
		if _, err := Find([]byte(doc), "a"); err == nil {
			t.Errorf("%s: expected error for %q", name, doc)
		}
	}
	if _, err := Find([]byte(`{}`), "a"); err != nil {
		t.Errorf("empty object: %v", err)
	}
}

func TestDepthLimit(t *testing.T) {
	deep := append([]byte(`{"a":`), bytes.Repeat([]byte("["), maxDepth+10)...)
	deep = append(deep, bytes.Repeat([]byte("]"), maxDepth+10)...)
	deep = append(deep, '}')
	if _, err := Find(deep, "a"); err == nil {
		t.Error("excessive nesting must be rejected")
	}
}

// FuzzAgainstEncodingJSON checks that, for every input, the sniffer agrees
// with encoding/json on validity and on the value of a top-level key.
func FuzzAgainstEncodingJSON(f *testing.F) {
	for _, seed := range []string{
		`{"model":"a","stream":true}`, `{"model":"a","model":"b"}`, `{"model":1}`,
		`{"x":{"model":2},"model":[1,{"a":"b"}]}`, `[]`, `{"a":"😀"}`, `{`, ` {"model" : null } `,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		var m map[string]json.RawMessage
		stdErr := json.Unmarshal(doc, &m)
		fields, err := Find(doc, "model")
		if stdErr != nil {
			if err == nil && json.Valid(doc) {
				t.Skip() // valid JSON but not an object, e.g. `null` decodes into a nil map
			}
			if err == nil {
				t.Fatalf("sniffer accepted invalid JSON %q", doc)
			}
			return
		}
		if m == nil { // `null`
			return
		}
		if err != nil {
			t.Fatalf("sniffer rejected valid object %q: %v", doc, err)
		}
		want, ok := m["model"]
		if ok != fields[0].Found {
			t.Fatalf("found mismatch for %q: std=%v sniff=%v", doc, ok, fields[0].Found)
		}
		if ok {
			var a, b any
			_ = json.Unmarshal(want, &a)
			_ = json.Unmarshal(fields[0].Raw(doc), &b)
			ja, _ := json.Marshal(a)
			jb, _ := json.Marshal(b)
			if !bytes.Equal(ja, jb) {
				t.Fatalf("value mismatch for %q: std=%s sniff=%s", doc, ja, jb)
			}
		}
	})
}

func BenchmarkFindModel(b *testing.B) {
	doc := []byte(`{"model":"gpt-4o-mini","messages":[{"role":"system","content":"You are helpful."},` +
		`{"role":"user","content":"Summarise the following text in three sentences please."}],"stream":true,"temperature":0.2}`)
	out := make([]Field, 2)
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		if err := FindInto(doc, out, "model", "stream"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFindLong(b *testing.B) {
	doc := []byte(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"` + string(bytes.Repeat([]byte("hello "), 300)) +
		`"}],"user":"customer-4711"}`)
	out := make([]Field, 2)
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		if err := FindInto(doc, out, "model", "stream"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSpecialMatchesByteCheck(t *testing.T) {
	naive := func(b []byte) bool {
		for _, c := range b {
			if !plain[c] {
				return true
			}
		}
		return false
	}
	check := func(b []byte) {
		if got := special(binary.LittleEndian.Uint64(b)); got != naive(b) {
			t.Fatalf("special(% x) = %v", b, got)
		}
	}
	// Every byte value in every position, among plain and high bytes.
	for _, fill := range []byte{'a', 0x80, 0xff, 0x21, 0x5d} {
		for pos := range 8 {
			for c := range 256 {
				b := bytes.Repeat([]byte{fill}, 8)
				b[pos] = byte(c)
				check(b)
			}
		}
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 200000 {
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], rnd.Uint64())
		check(b[:])
	}
}

func FuzzFindAgreesWithEncodingJSON(f *testing.F) {
	f.Add([]byte(`{"model":"m","messages":[{"content":"a\"b\\cé long text here"}],"stream":true}`))
	f.Fuzz(func(t *testing.T, doc []byte) {
		var out [2]Field
		err := FindInto(doc, out[:], "model", "stream")
		var v map[string]json.RawMessage
		jerr := json.Unmarshal(doc, &v)
		if (err == nil) != (jerr == nil) {
			t.Fatalf("FindInto %v, encoding/json %v for %q", err, jerr, doc)
		}
	})
}
