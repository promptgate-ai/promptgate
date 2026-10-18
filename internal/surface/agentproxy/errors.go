// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/llm/anthropic"
	"github.com/promptgate-ai/promptgate/internal/llm/openai"
)

// writeError answers in the error shape the client's SDK expects, so
// tools show PromptGate's message instead of a parse failure.
//
//	OpenAI:    {"error":{"message":…,"type":…,"code":…}}
//	Anthropic: {"type":"error","error":{"type":…,"message":…}}
func writeError(w http.ResponseWriter, fam Family, status int, msg string) {
	body := openai.ErrorBody(status, msg)
	if fam == FamilyAnthropic {
		body = anthropic.ErrorBody(status, msg)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
