// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
)

// JSON-RPC 2.0 and MCP error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603

	// Defined by MCP 2026-07-28 in its reserved range -32020…-32099.
	CodeHeaderMismatch                  = -32020
	CodeMissingRequiredClientCapability = -32021
	CodeUnsupportedProtocolVersion      = -32022

	// CodeResourceNotFound is the legacy (≤ 2025-11-25) resource error;
	// still accepted from old servers, never sent to modern clients.
	CodeResourceNotFound = -32002
)

// Error is a JSON-RPC error object.
type Error struct {
	Code    int64          `json:"code"`
	Message string         `json:"message"`
	Data    jsontext.Value `json:"data,omitzero"`
}

func (e *Error) Error() string { return fmt.Sprintf("mcp error %d: %s", e.Code, e.Message) }

// Errorf builds an error with a formatted message.
func Errorf(code int64, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// WithData attaches data, which must marshal.
func (e *Error) WithData(v any) *Error {
	if b, err := json.Marshal(v); err == nil {
		e.Data = b
	}
	return e
}

// versionData is the data of an UnsupportedProtocolVersion error.
type versionData struct {
	Supported []string `json:"supported"`
	Requested string   `json:"requested"`
}

// UnsupportedVersion is the error for a request in a version PromptGate
// doesn't speak; it lists the versions it does.
func UnsupportedVersion(requested string, supported []string) *Error {
	return Errorf(CodeUnsupportedProtocolVersion, "Unsupported protocol version").
		WithData(versionData{Supported: supported, Requested: requested})
}

// SupportedVersions reads the versions out of an UnsupportedProtocolVersion
// error; nil for any other error.
func SupportedVersions(e *Error) []string {
	if e == nil || e.Code != CodeUnsupportedProtocolVersion || e.Data == nil {
		return nil
	}
	var d versionData
	if json.Unmarshal(e.Data, &d) != nil {
		return nil
	}
	return d.Supported
}

// IsModernError reports whether code is one only a modern (2026-07-28+)
// peer sends — what tells a modern server from a legacy one.
func IsModernError(code int64) bool {
	return code <= CodeHeaderMismatch && code >= CodeUnsupportedProtocolVersion
}

// HTTPStatus is the status a Streamable HTTP server answers an error
// with: protocol and validation failures are 400, an unknown method 404;
// everything else travels as a JSON-RPC error in a 200.
func HTTPStatus(code int64) int {
	switch code {
	case CodeParseError, CodeInvalidRequest, CodeInvalidParams,
		CodeHeaderMismatch, CodeMissingRequiredClientCapability, CodeUnsupportedProtocolVersion:
		return http.StatusBadRequest
	case CodeMethodNotFound:
		return http.StatusNotFound
	}
	return http.StatusOK
}
