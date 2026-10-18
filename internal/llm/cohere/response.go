// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cohere

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

type response struct {
	ID           string       `json:"id"`
	FinishReason string       `json:"finish_reason"`
	Message      respMessage  `json:"message"`
	Usage        *usageFields `json:"usage"`
}

type respMessage struct {
	Content []content `json:"content"`
	// ToolPlan is the model's reasoning before calls; not part of the answer.
	ToolPlan  string     `json:"tool_plan"`
	ToolCalls []toolCall `json:"tool_calls"`
}

type tokenCounts struct {
	InputTokens  float64 `json:"input_tokens"`
	OutputTokens float64 `json:"output_tokens"`
}

type usageFields struct {
	BilledUnits *tokenCounts `json:"billed_units"`
	Tokens      *tokenCounts `json:"tokens"`
}

// usage prefers the token counts and falls back to billed units.
func (u *usageFields) usage() usage.Usage {
	if u == nil {
		return usage.Usage{}
	}
	c := u.Tokens
	if c == nil || c.InputTokens+c.OutputTokens == 0 {
		c = u.BilledUnits
	}
	if c == nil {
		return usage.Usage{}
	}
	return usage.Usage{Input: int64(c.InputTokens), Output: int64(c.OutputTokens)}
}

// DecodeResponse reads a non-streamed /v2/chat answer. Cohere doesn't
// echo the model, so Model stays empty.
func (Upstream) DecodeResponse(body []byte) (*llm.Response, error) {
	var r response
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := &llm.Response{ID: r.ID, Usage: r.Usage.usage()}
	for _, c := range r.Message.Content {
		if c.Type == "text" && c.Text != "" {
			out.Parts = append(out.Parts, llm.Part{Type: llm.PartText, Text: c.Text})
		}
	}
	for _, tc := range r.Message.ToolCalls {
		out.Parts = append(out.Parts, llm.Part{Type: llm.PartToolCall, ID: tc.ID, Name: tc.Function.Name,
			Args: llm.ObjectArgs([]byte(tc.Function.Arguments))})
	}
	out.Stop = stopReason(r.FinishReason, len(r.Message.ToolCalls) > 0)
	return out, nil
}

func stopReason(reason string, calls bool) llm.StopReason {
	switch reason {
	case "TOOL_CALL":
		return llm.StopToolUse
	case "MAX_TOKENS":
		return llm.StopMaxTokens
	case "STOP_SEQUENCE":
		return llm.StopSequence
	}
	if calls {
		return llm.StopToolUse
	}
	return llm.StopEnd // COMPLETE, ERROR, TIMEOUT
}
