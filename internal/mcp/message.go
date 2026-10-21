// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package mcp is PromptGate's Model Context Protocol core: JSON-RPC 2.0
// messages, protocol versions of both eras (modern per-request metadata
// from 2026-07-28, legacy initialize sessions up to 2025-11-25), `_meta`
// fields, the Streamable HTTP request headers and era detection. It is
// transport-agnostic; the gateway, its upstream clients and the control
// plane build on it.
//
// Messages are decoded with encoding/json/v2: member names match
// case-sensitively and duplicate members are rejected, so a message
// can't mean one thing to PromptGate's checks and another to the server
// behind it.
package mcp

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
)

// Kind is what a message is.
type Kind uint8

// Message kinds.
const (
	KindInvalid      Kind = iota
	KindRequest           // method + id
	KindNotification      // method, no id
	KindResult            // id + result
	KindError             // error, id unless it could not be read
)

// Message is one JSON-RPC 2.0 message. Params, Result and IDs stay raw:
// the gateway routes most messages without decoding their payload.
type Message struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id,omitzero"`
	Method  string         `json:"method,omitzero"`
	Params  jsontext.Value `json:"params,omitzero"`
	Result  jsontext.Value `json:"result,omitzero"`
	Error   *Error         `json:"error,omitzero"`
}

// Kind classifies a decoded message.
func (m *Message) Kind() Kind {
	switch {
	case m.Method != "" && m.Result == nil && m.Error == nil:
		if m.ID != nil {
			return KindRequest
		}
		return KindNotification
	case m.Method == "" && m.Result != nil && m.Error == nil && m.ID != nil:
		return KindResult
	case m.Method == "" && m.Result == nil && m.Error != nil:
		return KindError
	}
	return KindInvalid
}

// Decode parses and checks one message. Syntax errors come back as
// ParseError, structural ones (wrong version, null id, both result and
// error, non-object params) as InvalidRequest.
func Decode(b []byte) (*Message, *Error) {
	m := new(Message)
	if err := json.Unmarshal(b, m); err != nil {
		// Duplicate names and broken UTF-8 are well-formed JSON a peer may
		// read differently: refused as invalid, not as unparsable.
		if !jsontext.Value(b).IsValid(jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true)) {
			return nil, Errorf(CodeParseError, "parse error")
		}
		return nil, Errorf(CodeInvalidRequest, "invalid request: %v", err)
	}
	if e := m.check(); e != nil {
		return nil, e
	}
	return m, nil
}

// DecodeBatch parses a body that holds one message or, from legacy
// 2025-03-26 clients, a JSON array of them. batch tells which it was.
// An empty array is an InvalidRequest, as JSON-RPC requires.
func DecodeBatch(b []byte) (msgs []*Message, batch bool, e *Error) {
	t := bytes.TrimLeft(b, " \t\r\n")
	if len(t) == 0 || t[0] != '[' {
		m, e := Decode(b)
		if e != nil {
			return nil, false, e
		}
		return []*Message{m}, false, nil
	}
	var raws []jsontext.Value
	if err := json.Unmarshal(b, &raws); err != nil {
		return nil, true, Errorf(CodeParseError, "parse error")
	}
	if len(raws) == 0 {
		return nil, true, Errorf(CodeInvalidRequest, "invalid request: empty batch")
	}
	msgs = make([]*Message, len(raws))
	for i, raw := range raws {
		if msgs[i], e = Decode(raw); e != nil {
			return nil, true, e
		}
	}
	return msgs, true, nil
}

func (m *Message) check() *Error {
	if m.JSONRPC != "2.0" {
		return Errorf(CodeInvalidRequest, `invalid request: jsonrpc must be "2.0"`)
	}
	if m.ID != nil && !validID(m.ID) {
		// A null id is only legal on an error about an unreadable request.
		if !(m.Error != nil && m.ID.Kind() == 'n') {
			return Errorf(CodeInvalidRequest, "invalid request: id must be a string or an integer")
		}
		m.ID = nil
	}
	if m.Params != nil && m.Params.Kind() != '{' {
		return Errorf(CodeInvalidRequest, "invalid request: params must be an object")
	}
	if m.Result != nil && m.Result.Kind() != '{' {
		return Errorf(CodeInvalidRequest, "invalid request: result must be an object")
	}
	if m.Kind() == KindInvalid {
		return Errorf(CodeInvalidRequest, "invalid request: not a request, notification or response")
	}
	return nil
}

// validID reports whether id is a string or an integer (MCP forbids null
// and JSON-RPC discourages fractions).
func validID(id jsontext.Value) bool {
	switch id.Kind() {
	case '"':
		return true
	case '0':
		_, err := strconv.ParseInt(string(id), 10, 64)
		return err == nil
	}
	return false
}

// IDKey turns an id into a map key: strings and numbers never collide,
// and "a" written with escapes equals "a".
func IDKey(id jsontext.Value) (string, bool) {
	switch id.Kind() {
	case '"':
		var s string
		if json.Unmarshal(id, &s) != nil {
			return "", false
		}
		return "s:" + s, true
	case '0':
		n, err := strconv.ParseInt(string(id), 10, 64)
		if err != nil {
			return "", false
		}
		return "n:" + strconv.FormatInt(n, 10), true
	}
	return "", false
}

// IntID is the id n.
func IntID(n int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(n, 10)) }

// Encode writes the message as compact JSON.
func (m *Message) Encode() ([]byte, error) {
	m.JSONRPC = "2.0"
	return json.Marshal(m)
}

// NewRequest builds a request; params may be nil, raw JSON or any value.
func NewRequest(id jsontext.Value, method string, params any) (*Message, error) {
	p, err := raw(params)
	return &Message{JSONRPC: "2.0", ID: id, Method: method, Params: p}, err
}

// NewNotification builds a notification.
func NewNotification(method string, params any) (*Message, error) {
	p, err := raw(params)
	return &Message{JSONRPC: "2.0", Method: method, Params: p}, err
}

// NewResult builds a result response.
func NewResult(id jsontext.Value, result any) (*Message, error) {
	r, err := raw(result)
	if r == nil {
		r = jsontext.Value(`{}`)
	}
	return &Message{JSONRPC: "2.0", ID: id, Result: r}, err
}

// NewError builds an error response; id may be nil when the request's id
// could not be read.
func NewError(id jsontext.Value, e *Error) *Message {
	return &Message{JSONRPC: "2.0", ID: id, Error: e}
}

func raw(v any) (jsontext.Value, error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case jsontext.Value:
		return v, nil
	case []byte:
		return jsontext.Value(v), nil
	}
	b, err := json.Marshal(v)
	return jsontext.Value(b), err
}
