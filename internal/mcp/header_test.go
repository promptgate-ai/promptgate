// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"net/http"
	"testing"
	"unicode/utf8"
)

func TestHeaderValueEncoding(t *testing.T) {
	// The spec's own examples.
	for in, want := range map[string]string{
		"us-west1":           "us-west1",
		"Hello, 世界":          "=?base64?SGVsbG8sIOS4lueVjA==?=",
		" padded ":           "=?base64?IHBhZGRlZCA=?=",
		"line1\nline2":       "=?base64?bGluZTEKbGluZTI=?=",
		"=?base64?literal?=": "=?base64?PT9iYXNlNjQ/bGl0ZXJhbD89?=",
	} {
		if got := EncodeHeaderValue(in); got != want {
			t.Errorf("encode %q = %q, want %q", in, got, want)
		}
		if back, err := DecodeHeaderValue(want); err != nil || back != in {
			t.Errorf("decode %q = %q %v", want, back, err)
		}
	}
	for _, bad := range []string{"a\x00b", " lead", "trail ", "=?base64?!!!?=", "=?base64?/w==?=", "ü"} {
		if _, err := DecodeHeaderValue(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func FuzzHeaderValue(f *testing.F) {
	for _, s := range []string{"get_weather", "file:///a b", "日本", "=?base64?x?=", "\t", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		enc := EncodeHeaderValue(s)
		if !plainHeaderValue(enc) {
			t.Fatalf("%q encodes to an unsafe header value %q", s, enc)
		}
		back, err := DecodeHeaderValue(enc)
		if err != nil && utf8.ValidString(s) || err == nil && back != s {
			t.Fatalf("%q → %q → %q (%v)", s, enc, back, err)
		}
	})
}

func decoded(t *testing.T, s string) *Message {
	t.Helper()
	m, e := Decode([]byte(s))
	if e != nil {
		t.Fatal(e)
	}
	return m
}

func TestSetAndCheckHeaders(t *testing.T) {
	call := decoded(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wetter_für_morgen"}}`)
	h := http.Header{}
	SetHeaders(h, call, LatestModern)
	if h.Get(HeaderName) == "wetter_für_morgen" || CheckHeaders(h, call, LatestModern) != nil {
		t.Fatalf("headers %v must round-trip encoded", h)
	}
	read := decoded(t, `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"file:///a.json"}}`)
	h = http.Header{}
	SetHeaders(h, read, LatestModern)
	if h.Get(HeaderName) != "file:///a.json" || CheckHeaders(h, read, LatestModern) != nil {
		t.Fatalf("resource headers = %v", h)
	}
	list := decoded(t, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	h = http.Header{}
	SetHeaders(h, list, LatestModern)
	if h.Get(HeaderName) != "" || CheckHeaders(h, list, LatestModern) != nil {
		t.Fatalf("list headers = %v", h)
	}
}

func TestCheckHeadersMismatch(t *testing.T) {
	call := decoded(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_file"}}`)
	good := func() http.Header {
		h := http.Header{}
		SetHeaders(h, call, LatestModern)
		return h
	}
	for name, edit := range map[string]func(http.Header){
		"no version":     func(h http.Header) { h.Del(HeaderProtocolVersion) },
		"other version":  func(h http.Header) { h.Set(HeaderProtocolVersion, "2025-11-25") },
		"no method":      func(h http.Header) { h.Del(HeaderMethod) },
		"routed as list": func(h http.Header) { h.Set(HeaderMethod, "tools/list") },
		"no name":        func(h http.Header) { h.Del(HeaderName) },
		// A gateway routing on the header must not be fooled into
		// checking one tool while the server runs another.
		"other tool":   func(h http.Header) { h.Set(HeaderName, "list_dir") },
		"cased method": func(h http.Header) { h.Set(HeaderMethod, "Tools/Call") },
		"bad base64":   func(h http.Header) { h.Set(HeaderName, "=?base64?%%%?=") },
	} {
		h := good()
		edit(h)
		if e := CheckHeaders(h, call, LatestModern); e == nil || e.Code != CodeHeaderMismatch {
			t.Errorf("%s: %v", name, e)
		}
	}
}
