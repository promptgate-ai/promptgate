// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anthropic

import (
	"encoding/json"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

type response struct {
	ID           string     `json:"id"`
	Type         string     `json:"type"`
	Role         string     `json:"role"`
	Model        string     `json:"model"`
	Content      []block    `json:"content"`
	StopReason   *string    `json:"stop_reason"`
	StopSequence *string    `json:"stop_sequence"`
	Usage        usageBlock `json:"usage"`
}

type usageBlock struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CacheRead    int64 `json:"cache_read_input_tokens"`
	CacheWrite   int64 `json:"cache_creation_input_tokens"`
}

func toUsage(u usage.Usage) usageBlock {
	return usageBlock{InputTokens: u.Input, OutputTokens: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
}

func stopReason(s llm.StopReason) *string {
	r := "end_turn"
	switch s {
	case llm.StopMaxTokens:
		r = "max_tokens"
	case llm.StopToolUse:
		r = "tool_use"
	case llm.StopSequence:
		r = "stop_sequence"
	case llm.StopRefusal:
		r = "refusal"
	}
	return &r
}

// EncodeResponse renders a complete answer as a Message.
func (Client) EncodeResponse(r *llm.Response) ([]byte, error) {
	out := response{ID: messageID(r.ID), Type: "message", Role: "assistant", Model: r.Model,
		Content: []block{}, StopReason: stopReason(r.Stop), Usage: toUsage(r.Usage)}
	for _, p := range r.Parts {
		switch p.Type {
		case llm.PartText:
			out.Content = append(out.Content, block{Type: "text", Text: p.Text})
		case llm.PartToolCall:
			out.Content = append(out.Content, block{Type: "tool_use", ID: toolID(p.ID), Name: p.Name, Input: llm.ObjectArgs(p.Args)})
		}
	}
	return json.Marshal(out)
}

func messageID(id string) string {
	if id == "" {
		return llm.NewID("msg_")
	}
	return id
}

func toolID(id string) string {
	if id == "" {
		return llm.NewID("toolu_")
	}
	return id
}

// EncodeError renders {"type":"error","error":{"type","message"}}.
func (Client) EncodeError(status int, msg string) []byte { return ErrorBody(status, msg) }

// ErrorBody is EncodeError for callers outside the llm registry.
func ErrorBody(status int, msg string) []byte {
	b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{
		"type": ErrorType(status), "message": msg,
	}})
	return append(b, '\n')
}

// ErrorType maps a status to Anthropic's error type.
func ErrorType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "invalid_request_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusPaymentRequired:
		return "billing_error"
	case 529:
		return "overloaded_error"
	}
	return "api_error"
}
