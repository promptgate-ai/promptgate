// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package cohere speaks the Cohere v2 Chat API (POST /v2/chat) as a
// provider format: it encodes canonical requests and decodes buffered
// and streamed answers.
package cohere

import (
	"bytes"
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// Upstream is the Cohere v2 Chat format.
type Upstream struct{}

func init() { llm.RegisterUpstream("cohere", Upstream{}) }

// maxErrorText caps a raw error body used as the message.
const maxErrorText = 500

// ErrorMessage extracts the message of a Cohere error body:
// {"message": …}, or {"error": {"message": …}} from proxies in front of
// it, else the trimmed body.
func (Upstream) ErrorMessage(body []byte) string {
	var e struct {
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil {
		if e.Message != "" {
			return e.Message
		}
		var inner struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(e.Error, &inner) == nil && inner.Message != "" {
			return inner.Message
		}
	}
	t := bytes.TrimSpace(body)
	if len(t) > maxErrorText {
		t = t[:maxErrorText]
	}
	return string(t)
}
