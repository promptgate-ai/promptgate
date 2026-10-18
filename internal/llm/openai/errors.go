// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"bytes"
	"encoding/json"
	"net/http"
)

// EncodeError renders {"error":{"message","type","code"}}, the shape
// OpenAI SDKs parse.
func (Client) EncodeError(status int, msg string) []byte {
	return ErrorBody(status, msg)
}

// ErrorBody is EncodeError for callers outside the llm registry.
func ErrorBody(status int, msg string) []byte {
	typ := ErrorType(status)
	b, _ := json.Marshal(map[string]any{"error": map[string]any{
		"message": msg, "type": typ, "code": "promptgate_" + typ,
	}})
	return append(b, '\n')
}

// ErrorType maps a status to OpenAI's error type.
func ErrorType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusRequestEntityTooLarge, http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
		return "invalid_request_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusPaymentRequired:
		return "insufficient_quota"
	}
	return "gateway_error"
}

// ErrorMessage reads {"error":{"message"}} and the variants compatible
// providers use ({"error":"…"}, {"message":"…"}, {"detail":"…"}).
func (Upstream) ErrorMessage(body []byte) string { return Message(body) }

// Message extracts an error message from common error shapes, falling
// back to the trimmed body.
func Message(body []byte) string {
	var e struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &e) == nil {
		var nested struct {
			Message string `json:"message"`
		}
		var s string
		switch {
		case json.Unmarshal(e.Error, &nested) == nil && nested.Message != "":
			return nested.Message
		case json.Unmarshal(e.Error, &s) == nil && s != "":
			return s
		case e.Message != "":
			return e.Message
		case json.Unmarshal(e.Detail, &s) == nil && s != "":
			return s
		}
	}
	b := bytes.TrimSpace(body)
	if len(b) > 500 {
		b = append(b[:500:500], "…"...)
	}
	return string(b)
}
