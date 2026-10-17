// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/json"
	"net/http"
)

// writeError answers in the error shape the client's SDK expects, so
// tools show PromptGate's message instead of a parse failure.
//
//	OpenAI:    {"error":{"message":…,"type":…,"code":…}}
//	Anthropic: {"type":"error","error":{"type":…,"message":…}}
func writeError(w http.ResponseWriter, fam Family, status int, msg string) {
	var body any
	if fam == FamilyAnthropic {
		body = map[string]any{"type": "error", "error": map[string]string{
			"type": anthropicType(status), "message": msg,
		}}
	} else {
		body = map[string]any{"error": map[string]any{
			"message": msg, "type": openAIType(status), "code": "promptgate_" + openAIType(status),
		}}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func openAIType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusRequestEntityTooLarge, http.StatusBadRequest:
		return "invalid_request_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusPaymentRequired:
		return "insufficient_quota"
	default:
		return "gateway_error"
	}
}

func anthropicType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusBadRequest:
		return "invalid_request_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusPaymentRequired:
		return "billing_error"
	default:
		return "api_error"
	}
}
