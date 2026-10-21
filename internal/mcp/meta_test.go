// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/json/jsontext"
	"slices"
	"testing"
)

const modernParams = `{"name":"t","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientInfo":{"name":"c","version":"1"},` +
	`"io.modelcontextprotocol/clientCapabilities":{},"progressToken":"p","com.example/x":1}}`

func TestReadMeta(t *testing.T) {
	rm, e := ReadMeta(jsontext.Value(modernParams))
	if e != nil || rm.ProtocolVersion != "2026-07-28" || rm.ClientInfo.Name != "c" ||
		string(rm.ProgressToken) != `"p"` || rm.Era() != EraModern || rm.CheckModern() != nil {
		t.Fatalf("meta = %+v %v", rm, e)
	}
	for _, p := range []string{``, `{}`, `{"_meta":{}}`, `{"_meta":{"progressToken":3}}`} {
		rm, e := ReadMeta(jsontext.Value(p))
		if e != nil || rm.Era() != EraLegacy {
			t.Errorf("%s: %+v %v", p, rm, e)
		}
	}
	for _, p := range []string{`{"_meta":[]}`, `{"_meta":{"io.modelcontextprotocol/protocolVersion":1}}`} {
		if _, e := ReadMeta(jsontext.Value(p)); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("%s: %v", p, e)
		}
	}
}

func TestCheckModern(t *testing.T) {
	for _, c := range []struct {
		meta RequestMeta
		code int64
	}{
		{RequestMeta{ProtocolVersion: "2026-07-28"}, CodeInvalidParams}, // no capabilities
		{RequestMeta{ClientCapabilities: jsontext.Value(`{}`)}, CodeInvalidParams},
		{RequestMeta{ProtocolVersion: "2026-07-28", ClientCapabilities: jsontext.Value(`[]`)}, CodeInvalidParams},
		{RequestMeta{ProtocolVersion: "2025-11-25", ClientCapabilities: jsontext.Value(`{}`)}, CodeUnsupportedProtocolVersion},
		{RequestMeta{ProtocolVersion: "2099-01-01", ClientCapabilities: jsontext.Value(`{}`)}, CodeUnsupportedProtocolVersion},
	} {
		e := c.meta.CheckModern()
		if e == nil || e.Code != c.code {
			t.Errorf("%+v: %v, want %d", c.meta, e, c.code)
		}
	}
	e := RequestMeta{ProtocolVersion: "1900-01-01", ClientCapabilities: jsontext.Value(`{}`)}.CheckModern()
	if got := SupportedVersions(e); !slices.Equal(got, ModernVersions()) {
		t.Errorf("an unsupported version must list only modern versions: %v", got)
	}
}

func TestEditMeta(t *testing.T) {
	stripped, e := StripModernMeta(jsontext.Value(modernParams))
	if e != nil || string(stripped) != `{"name":"t","_meta":{"progressToken":"p","com.example/x":1}}` {
		t.Fatalf("strip = %s %v", stripped, e)
	}
	set := ModernMeta("2026-07-28", Implementation{Name: "promptgate", Version: "0.7.0"}, nil)
	added, e := EditMeta(jsontext.Value(`{"name":"t"}`), set)
	if e != nil {
		t.Fatal(e)
	}
	rm, _ := ReadMeta(added)
	if rm.CheckModern() != nil || rm.ClientInfo.Name != "promptgate" {
		t.Fatalf("added = %s", added)
	}
	if out, _ := EditMeta(nil, set); out == nil || !out.IsValid() {
		t.Errorf("nil params = %s", out)
	}
	if out, e := EditMeta(jsontext.Value(`{"a":1}`), nil, MetaClientInfo); e != nil || string(out) != `{"a":1}` {
		t.Errorf("nothing to remove = %s %v", out, e)
	}
	if _, e := EditMeta(jsontext.Value(`{"_meta":1}`), set); e == nil {
		t.Error("a non-object _meta must fail")
	}
}

func TestResultType(t *testing.T) {
	for in, want := range map[string]string{
		`{}`:                                     ResultComplete,
		`{"resultType":"input_required"}`:        ResultInputRequired,
		`{"content":[],"resultType":"complete"}`: ResultComplete,
		`{"resultType":7}`:                       "",
	} {
		if got := ResultType(jsontext.Value(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	if got := string(WithResultType(jsontext.Value(`{"content":[]}`))); got != `{"resultType":"complete","content":[]}` {
		t.Errorf("added = %s", got)
	}
	if got := string(WithResultType(jsontext.Value(`{"resultType":"input_required"}`))); got != `{"resultType":"input_required"}` {
		t.Errorf("kept = %s", got)
	}
	if got := string(WithResultType(nil)); got != `{"resultType":"complete"}` {
		t.Errorf("nil = %s", got)
	}
}

func TestCallAndInitialize(t *testing.T) {
	m, _ := Decode([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"a","arguments":{"x":1}}}`))
	if p, e := Call(m); e != nil || p.Name != "a" || string(p.Arguments) != `{"x":1}` {
		t.Errorf("call = %+v %v", p, e)
	}
	for _, params := range []string{`{}`, `{"name":"a","arguments":[]}`, `{"name":1}`} {
		m, _ := Decode([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + params + `}`))
		if _, e := Call(m); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("%s: %v", params, e)
		}
	}
	m, _ = Decode([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"claude-code","version":"2"},"capabilities":{}}}`))
	if p, e := Initialize(m); e != nil || p.ProtocolVersion != "2025-06-18" || p.ClientInfo.Name != "claude-code" {
		t.Errorf("initialize = %+v %v", p, e)
	}
	m, _ = Decode([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if _, e := Initialize(m); e == nil {
		t.Error("initialize without a version must fail")
	}
}
