// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// Streamable HTTP headers.
const (
	HeaderProtocolVersion = "MCP-Protocol-Version"
	HeaderMethod          = "Mcp-Method"
	HeaderName            = "Mcp-Name"
	HeaderSessionID       = "Mcp-Session-Id" // legacy sessions only
	HeaderParamPrefix     = "Mcp-Param-"
)

const (
	b64Prefix = "=?base64?"
	b64Suffix = "?="
)

// errHeaderValue marks a header value that is neither plain ASCII nor a
// well-formed base64 sentinel.
var errHeaderValue = errors.New("mcp: malformed header value")

// EncodeHeaderValue makes s safe for an Mcp-Name or Mcp-Param-* header:
// plain visible ASCII stays as is, anything else — non-ASCII, control
// characters, surrounding spaces, or text that looks like the sentinel
// itself — becomes =?base64?…?=.
func EncodeHeaderValue(s string) string {
	if plainHeaderValue(s) && !isSentinel(s) {
		return s
	}
	return b64Prefix + base64.StdEncoding.EncodeToString([]byte(s)) + b64Suffix
}

// DecodeHeaderValue reverses EncodeHeaderValue and rejects values a
// conforming client can't have sent.
func DecodeHeaderValue(v string) (string, error) {
	if isSentinel(v) {
		b, err := base64.StdEncoding.Strict().DecodeString(v[len(b64Prefix) : len(v)-len(b64Suffix)])
		if err != nil || !utf8.Valid(b) {
			return "", errHeaderValue
		}
		return string(b), nil
	}
	if !plainHeaderValue(v) {
		return "", errHeaderValue
	}
	return v, nil
}

func isSentinel(s string) bool {
	return len(s) >= len(b64Prefix)+len(b64Suffix) &&
		strings.HasPrefix(s, b64Prefix) && strings.HasSuffix(s, b64Suffix)
}

// plainHeaderValue: visible ASCII, space and tab, no surrounding
// whitespace (RFC 9110 field values as MCP restricts them).
func plainHeaderValue(s string) bool {
	if s != strings.TrimSpace(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 0x20 || c > 0x7e) && c != '\t' {
			return false
		}
	}
	return true
}

// NameOf is the value Mcp-Name mirrors: params.name for tools/call and
// prompts/get, params.uri for resources/read. ok is false for methods
// without a name header.
func NameOf(m *Message) (name string, ok bool) {
	key := "name"
	switch m.Method {
	case MethodToolsCall, MethodPromptsGet:
	case MethodResourcesRead:
		key = "uri"
	default:
		return "", false
	}
	var f [1]jsonsniff.Field
	if len(m.Params) == 0 || jsonsniff.FindInto(m.Params, f[:], key) != nil {
		return "", true
	}
	name, _ = f[0].String(m.Params)
	return name, true
}

// SetHeaders adds the request headers a modern Streamable HTTP request
// needs: protocol version, method and, where defined, the name.
func SetHeaders(h http.Header, m *Message, version string) {
	h.Set(HeaderProtocolVersion, version)
	h.Set(HeaderMethod, m.Method)
	if name, ok := NameOf(m); ok {
		h.Set(HeaderName, EncodeHeaderValue(name))
	}
}

// CheckHeaders is the server validation of a modern request: the
// mirrored headers must be present and agree with the body (version from
// _meta). Mcp-Param-* headers are the tool server's business; PromptGate
// forwards them untouched.
func CheckHeaders(h http.Header, m *Message, version string) *Error {
	mismatch := func(header, got, want string) *Error {
		return Errorf(CodeHeaderMismatch, "Header mismatch: %s header value %q does not match body value %q", header, got, want)
	}
	if got := h.Get(HeaderProtocolVersion); got != version {
		return mismatch(HeaderProtocolVersion, got, version)
	}
	if got := h.Get(HeaderMethod); got != m.Method {
		return mismatch(HeaderMethod, got, m.Method)
	}
	want, ok := NameOf(m)
	if !ok {
		return nil
	}
	raw := h.Get(HeaderName)
	got, err := DecodeHeaderValue(raw)
	if err != nil || raw == "" && want != "" || got != want {
		return mismatch(HeaderName, raw, want)
	}
	return nil
}
