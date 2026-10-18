// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package llm

import (
	"errors"
	"io"
	"regexp"
	"slices"
	"testing"
)

func TestNewID(t *testing.T) {
	a, b := NewID("msg_"), NewID("msg_")
	if !regexp.MustCompile(`^msg_[0-9a-f]{24}$`).MatchString(a) || a == b {
		t.Errorf("ids %q %q", a, b)
	}
}

func TestTextAndImages(t *testing.T) {
	parts := []Part{{Type: PartText, Text: "a"}, {Type: PartImage, URL: "u"}, {Type: PartText, Text: "b"},
		{Type: PartToolCall, Name: "x"}}
	if JoinText(parts) != "ab" || JoinText(nil) != "" {
		t.Error("JoinText")
	}
	if im := Images(parts); len(im) != 1 || im[0].URL != "u" || Images(nil) != nil {
		t.Errorf("Images = %v", im)
	}
}

func TestObjectArgs(t *testing.T) {
	cases := map[string]string{
		`{"a":1}`:       `{"a":1}`,
		"  {\"a\":1}\n": `{"a":1}`,
		`[1,2]`:         `{}`,
		``:              `{}`,
		`{"a":`:         `{}`,
		`"x"`:           `{}`,
	}
	for in, want := range cases {
		if got := string(ObjectArgs([]byte(in))); got != want {
			t.Errorf("ObjectArgs(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestToolNames(t *testing.T) {
	msgs := []Message{
		{Role: RoleAssistant, Parts: []Part{{Type: PartText}, {Type: PartToolCall, ID: "c1", Name: "f"}}},
		{Role: RoleUser, Parts: []Part{{Type: PartToolResult, ID: "c1"}}},
		{Role: RoleAssistant, Parts: []Part{{Type: PartToolCall, ID: "c2", Name: "g"}}},
	}
	if n := ToolNames(msgs); len(n) != 2 || n["c1"] != "f" || n["c2"] != "g" {
		t.Errorf("ToolNames = %v", n)
	}
}

func TestDataURLs(t *testing.T) {
	if got := DataURL(Part{MediaType: "image/png", Data: "QUJD"}); got != "data:image/png;base64,QUJD" {
		t.Errorf("DataURL = %s", got)
	}
	if got := DataURL(Part{URL: "https://x/y.png", Data: "ignored"}); got != "https://x/y.png" {
		t.Errorf("DataURL url = %s", got)
	}
	if mt, d, ok := ParseDataURL("data:image/jpeg;base64,AAA="); !ok || mt != "image/jpeg" || d != "AAA=" {
		t.Errorf("parse = %s %s %v", mt, d, ok)
	}
	for _, bad := range []string{"https://x/y.png", "data:text/plain,hello", "data:image/png;base64"} {
		if _, _, ok := ParseDataURL(bad); ok {
			t.Errorf("ParseDataURL(%q) ok", bad)
		}
	}
	if p := ImagePart("data:image/gif;base64,R0lG"); p.Type != PartImage || p.MediaType != "image/gif" || p.Data != "R0lG" || p.URL != "" {
		t.Errorf("ImagePart data = %+v", p)
	}
	if p := ImagePart("https://x/y.png"); p.Type != PartImage || p.URL != "https://x/y.png" || p.Data != "" {
		t.Errorf("ImagePart url = %+v", p)
	}
}

func TestUnsupported(t *testing.T) {
	err := Unsupported("document content", "Gemini")
	if !errors.Is(err, ErrUnsupported) || err.Error() != "document content cannot be translated to Gemini" {
		t.Errorf("err = %v", err)
	}
}

type fakeClient struct{}

func (fakeClient) DecodeRequest([]byte) (*Request, error)           { return &Request{}, nil }
func (fakeClient) EncodeResponse(*Response) ([]byte, error)         { return nil, nil }
func (fakeClient) NewStreamWriter(io.Writer, *Request) StreamWriter { return nil }
func (fakeClient) EncodeError(int, string) []byte                   { return nil }

type fakeUpstream struct{ n int }

func (fakeUpstream) EncodeRequest(*Request, string) (Call, error) { return Call{}, nil }
func (fakeUpstream) DecodeResponse([]byte) (*Response, error)     { return nil, nil }
func (fakeUpstream) NewStreamReader() StreamReader                { return nil }
func (fakeUpstream) ErrorMessage([]byte) string                   { return "" }

func TestRegistry(t *testing.T) {
	if _, ok := ClientFormat("test-client-x"); ok {
		t.Fatal("unregistered client found")
	}
	RegisterClient("test-client-x", fakeClient{})
	if c, ok := ClientFormat("test-client-x"); !ok || c == nil {
		t.Error("client not found")
	}
	RegisterUpstream("test-zz", fakeUpstream{n: 1})
	RegisterUpstream("test-aa", fakeUpstream{n: 2})
	RegisterUpstream("test-zz", fakeUpstream{n: 3}) // replaces
	if u, ok := UpstreamFormat("test-zz"); !ok || u.(fakeUpstream).n != 3 {
		t.Errorf("upstream = %v %v", u, ok)
	}
	if _, ok := UpstreamFormat("test-none"); ok {
		t.Error("unknown upstream found")
	}
	types := UpstreamTypes()
	if !slices.IsSorted(types) || !slices.Contains(types, "test-aa") || !slices.Contains(types, "test-zz") {
		t.Errorf("types = %v", types)
	}
}
