// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"bytes"
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// response is a GenerateContentResponse: a whole answer, or one chunk
// of a stream.
type response struct {
	Candidates []struct {
		Content      content `json:"content"`
		FinishReason string  `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata *usageMetadata `json:"usageMetadata"`
	ModelVersion  string         `json:"modelVersion"`
	ResponseID    string         `json:"responseId"`
}

type usageMetadata struct {
	PromptTokenCount        int64 `json:"promptTokenCount"`
	CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
	ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
	CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
}

// usage maps Gemini's counts: cached tokens are part of the prompt
// count, and thinking is billed as output.
func (m *usageMetadata) usage(model string) usage.Usage {
	return usage.Usage{
		Input:     m.PromptTokenCount - m.CachedContentTokenCount,
		Output:    m.CandidatesTokenCount + m.ThoughtsTokenCount,
		CacheRead: m.CachedContentTokenCount,
		Model:     model,
	}
}

// DecodeResponse reads a generateContent answer.
func (Upstream) DecodeResponse(body []byte) (*llm.Response, error) {
	var r response
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := &llm.Response{ID: r.ResponseID, Model: r.ModelVersion}
	if out.ID == "" {
		out.ID = llm.NewID("gemini-")
	}
	if r.UsageMetadata != nil {
		out.Usage = r.UsageMetadata.usage(r.ModelVersion)
	}
	if len(r.Candidates) == 0 {
		if r.PromptFeedback != nil && r.PromptFeedback.BlockReason != "" {
			out.Stop = llm.StopRefusal
		}
		return out, nil
	}
	c := r.Candidates[0]
	calls := false
	for _, p := range c.Content.Parts {
		switch {
		case p.FunctionCall != nil:
			calls = true
			out.Parts = append(out.Parts, toolCall(p.FunctionCall))
		case p.Text != "" && !p.Thought:
			out.Parts = append(out.Parts, llm.Part{Type: llm.PartText, Text: p.Text})
		}
	}
	out.Stop = stopReason(c.FinishReason, calls)
	return out, nil
}

func toolCall(fc *functionCall) llm.Part {
	id := fc.ID
	if id == "" {
		id = llm.NewID("call_")
	}
	return llm.Part{Type: llm.PartToolCall, ID: id, Name: fc.Name, Args: llm.ObjectArgs(fc.Args)}
}

// stopReason maps finishReason; Gemini reports STOP after function calls.
func stopReason(reason string, calls bool) llm.StopReason {
	switch reason {
	case "MAX_TOKENS":
		return llm.StopMaxTokens
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
		return llm.StopRefusal
	}
	if calls {
		return llm.StopToolUse
	}
	return llm.StopEnd
}

// maxErrorText caps a non-JSON error body quoted back to the client.
const maxErrorText = 500

// ErrorMessage extracts error.message from a Gemini error body.
func (Upstream) ErrorMessage(body []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	t := bytes.TrimSpace(body)
	if len(t) > maxErrorText {
		t = t[:maxErrorText]
	}
	return string(t)
}
