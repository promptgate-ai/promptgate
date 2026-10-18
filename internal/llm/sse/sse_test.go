// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package sse

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

type got struct{ name, data string }

func collect(p *Parser, chunks ...string) ([]got, error) {
	var out []got
	fn := func(e Event) error {
		out = append(out, got{e.Name, string(e.Data)})
		return nil
	}
	for _, c := range chunks {
		if err := p.Feed([]byte(c), fn); err != nil {
			return out, err
		}
	}
	return out, p.Flush(fn)
}

const stream = ": comment\r\nevent: a\r\ndata: one\r\n\r\n" +
	"data: two\ndata:three\n\n" +
	"\n\n" +
	"event: ignored-without-data\n\n" +
	"event: b\ndata: {\"x\":1}\nid: 7\nretry: 10\n\n" +
	"event: tail\ndata: last"

var want = []got{{"a", "one"}, {"", "two\nthree"}, {"b", `{"x":1}`}, {"tail", "last"}}

func TestParserWhole(t *testing.T) {
	out, err := collect(&Parser{}, stream)
	if err != nil || !reflect.DeepEqual(out, want) {
		t.Errorf("got %q %v", out, err)
	}
}

func TestParserByteByByte(t *testing.T) {
	chunks := make([]string, len(stream))
	for i := range stream {
		chunks[i] = stream[i : i+1]
	}
	out, err := collect(&Parser{}, chunks...)
	if err != nil || !reflect.DeepEqual(out, want) {
		t.Errorf("got %q %v", out, err)
	}
}

func TestFlushEmpty(t *testing.T) {
	out, err := collect(&Parser{}, "data: x\n\n")
	if err != nil || len(out) != 1 {
		t.Errorf("got %q %v", out, err)
	}
	var p Parser
	if err := p.Flush(func(Event) error { t.Error("no event expected"); return nil }); err != nil {
		t.Error(err)
	}
}

func TestCallbackError(t *testing.T) {
	boom := errors.New("boom")
	var p Parser
	fail := func(Event) error { return boom }
	if err := p.Feed([]byte("data: x\n\n"), fail); !errors.Is(err, boom) {
		t.Errorf("Feed err = %v", err)
	}
	p = Parser{}
	_ = p.Feed([]byte("data: tail-without-blank-line"), fail)
	if err := p.Flush(fail); !errors.Is(err, boom) {
		t.Errorf("Flush err = %v", err)
	}
	p = Parser{}
	_ = p.Feed([]byte("data: x\n"), fail)
	if err := p.Flush(fail); !errors.Is(err, boom) {
		t.Errorf("Flush pending err = %v", err)
	}
}

func TestWrite(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, "message_start", []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := Write(&b, "", []byte(`[DONE]`)); err != nil {
		t.Fatal(err)
	}
	if b.String() != "event: message_start\ndata: {\"a\":1}\n\ndata: [DONE]\n\n" {
		t.Errorf("%q", b.String())
	}
	out, _ := collect(&Parser{}, b.String())
	if len(out) != 2 || out[0] != (got{"message_start", `{"a":1}`}) || out[1] != (got{"", "[DONE]"}) {
		t.Errorf("round trip %q", out)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestWriteError(t *testing.T) {
	if err := Write(failWriter{}, "x", nil); err == nil {
		t.Error("write error lost")
	}
}
