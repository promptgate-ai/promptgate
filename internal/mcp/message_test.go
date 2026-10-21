// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/json/jsontext"
	"net/http"
	"testing"
)

func TestDecodeKinds(t *testing.T) {
	for in, want := range map[string]Kind{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`:                      KindRequest,
		`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{}}`:        KindRequest,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`:              KindNotification,
		`{"jsonrpc":"2.0","id":1,"result":{}}`:                                KindResult,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"nope"}}`:   KindError,
		`{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"bad"}}`: KindError,
		`{"jsonrpc":"2.0","error":{"code":-32700,"message":"bad"}}`:           KindError,
	} {
		m, e := Decode([]byte(in))
		if e != nil {
			t.Errorf("%s: %v", in, e)
			continue
		}
		if m.Kind() != want {
			t.Errorf("%s: kind %d, want %d", in, m.Kind(), want)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	for in, code := range map[string]int64{
		`{"jsonrpc":"2.0","id":1,"method":`:                                    CodeParseError,
		`not json`:                                                             CodeParseError,
		`{"jsonrpc":"1.0","id":1,"method":"x"}`:                                CodeInvalidRequest,
		`{"id":1,"method":"x"}`:                                                CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":null,"method":"x"}`:                             CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1.5,"method":"x"}`:                              CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1e3,"method":"x"}`:                              CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":true,"method":"x"}`:                             CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":{},"method":"x"}`:                               CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"method":"x","params":[1]}`:                   CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"result":[]}`:                                 CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"result":{},"error":{"code":1,"message":""}}`: CodeInvalidRequest,
		`{"jsonrpc":"2.0","result":{}}`:                                        CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1}`:                                             CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"method":"x","result":{}}`:                    CodeInvalidRequest,
		// A duplicate member could mean one thing here and another upstream.
		`{"jsonrpc":"2.0","id":1,"method":"a","method":"b"}`:           CodeInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"method":"x","params":{"a":1,"a":2}}`: CodeInvalidRequest,
		`[]`: CodeInvalidRequest,
	} {
		_, e := Decode([]byte(in))
		if e == nil || e.Code != code {
			t.Errorf("%s: got %v, want code %d", in, e, code)
		}
	}
}

func TestDecodeCaseSensitive(t *testing.T) {
	// "Method" is not "method": the message has no method and is invalid
	// instead of quietly becoming a request.
	if _, e := Decode([]byte(`{"jsonrpc":"2.0","id":1,"Method":"tools/call"}`)); e == nil {
		t.Error("a differently cased member must not count")
	}
}

func TestDecodeBatch(t *testing.T) {
	msgs, batch, e := DecodeBatch([]byte(` [{"jsonrpc":"2.0","id":1,"method":"a"},{"jsonrpc":"2.0","method":"b"}]`))
	if e != nil || !batch || len(msgs) != 2 || msgs[1].Kind() != KindNotification {
		t.Fatalf("batch = %v %v %v", msgs, batch, e)
	}
	msgs, batch, e = DecodeBatch([]byte(`{"jsonrpc":"2.0","id":1,"method":"a"}`))
	if e != nil || batch || len(msgs) != 1 {
		t.Fatalf("single = %v %v %v", msgs, batch, e)
	}
	for _, in := range []string{`[]`, `[1]`, `[{"jsonrpc":"2.0"}]`, `[`} {
		if _, _, e := DecodeBatch([]byte(in)); e == nil {
			t.Errorf("%s: accepted", in)
		}
	}
}

func TestIDKey(t *testing.T) {
	a, _ := IDKey(jsontext.Value(`"a"`))
	b, _ := IDKey(jsontext.Value(`"a"`))
	one, _ := IDKey(jsontext.Value(`1`))
	str1, _ := IDKey(jsontext.Value(`"1"`))
	if a != b || one == str1 {
		t.Errorf("keys: %q %q %q %q", a, b, one, str1)
	}
	if _, ok := IDKey(jsontext.Value(`null`)); ok {
		t.Error("null has no key")
	}
	if _, ok := IDKey(jsontext.Value(`99999999999999999999`)); ok {
		t.Error("ids beyond int64 have no key")
	}
}

func TestBuildAndEncode(t *testing.T) {
	req, err := NewRequest(IntID(7), MethodToolsCall, CallParams{Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := req.Encode()
	if err != nil || string(b) != `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"x"}}` {
		t.Fatalf("encode = %s %v", b, err)
	}
	n, _ := NewNotification(MethodInitialized, nil)
	if b, _ := n.Encode(); string(b) != `{"jsonrpc":"2.0","method":"notifications/initialized"}` {
		t.Errorf("notification = %s", b)
	}
	r, _ := NewResult(jsontext.Value(`"q"`), nil)
	if b, _ := r.Encode(); string(b) != `{"jsonrpc":"2.0","id":"q","result":{}}` {
		t.Errorf("empty result = %s", b)
	}
	e := NewError(nil, Errorf(CodeParseError, "parse error"))
	if b, _ := e.Encode(); string(b) != `{"jsonrpc":"2.0","error":{"code":-32700,"message":"parse error"}}` {
		t.Errorf("error = %s", b)
	}
	if _, err := NewRequest(IntID(1), "x", func() {}); err == nil {
		t.Error("unmarshalable params must fail")
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"a","_meta":{"progressToken":1}}}`,
		`{"jsonrpc":"2.0","id":"x","result":{"resultType":"complete"}}`,
		`{"jsonrpc":"2.0","error":{"code":-32022,"message":"m","data":{"supported":["2026-07-28"]}}}`,
		`[{"jsonrpc":"2.0","method":"n"}]`,
		`{"jsonrpc":"2.0","id":"\ud800","method":"x"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		msgs, _, e := DecodeBatch(b)
		if e != nil {
			return
		}
		for _, m := range msgs {
			if m.Kind() == KindInvalid {
				t.Fatalf("decoded an invalid message: %s", b)
			}
			out, err := m.Encode()
			if err != nil {
				t.Fatalf("re-encode: %v", err)
			}
			again, e := Decode(out)
			if e != nil || again.Kind() != m.Kind() || again.Method != m.Method {
				t.Fatalf("round trip changed %s → %s (%v)", b, out, e)
			}
			_, _ = ReadMeta(m.Params)
			_, _ = NameOf(m)
		}
	})
}

// BenchmarkInboundCall is the per-call protocol work on the hot path:
// decode, read _meta, validate the mirrored headers.
func BenchmarkInboundCall(b *testing.B) {
	body := []byte(`{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"read_file",` +
		`"arguments":{"path":"/srv/docs/README.md"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"claude-code","version":"2.1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`)
	h := http.Header{}
	m, _ := Decode(body)
	SetHeaders(h, m, LatestModern)
	b.ReportAllocs()
	for b.Loop() {
		m, e := Decode(body)
		if e != nil {
			b.Fatal(e)
		}
		rm, _ := ReadMeta(m.Params)
		if rm.CheckModern() != nil || CheckHeaders(h, m, rm.ProtocolVersion) != nil {
			b.Fatal("invalid")
		}
	}
}
