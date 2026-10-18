// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// DecodeResponse reads a non-streamed Chat Completions answer.
func (Upstream) DecodeResponse(body []byte) (*llm.Response, error) {
	var in chatResponse
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	if len(in.Choices) == 0 || in.Choices[0].Message == nil {
		return nil, errors.New("response has no choices")
	}
	c := in.Choices[0]
	r := &llm.Response{ID: in.ID, Model: in.Model, Usage: fromUsage(in.Usage)}
	if m := c.Message; m.Content != nil && *m.Content != "" {
		r.Parts = append(r.Parts, llm.Part{Type: llm.PartText, Text: *m.Content})
	} else if m.Refusal != nil {
		r.Parts = append(r.Parts, llm.Part{Type: llm.PartText, Text: *m.Refusal})
	}
	for _, tc := range c.Message.ToolCalls {
		r.Parts = append(r.Parts, llm.Part{Type: llm.PartToolCall, ID: tc.ID, Name: tc.Function.Name,
			Args: llm.ObjectArgs([]byte(tc.Function.Arguments))})
	}
	r.Stop = fromFinish(c.FinishReason)
	return r, nil
}

func fromFinish(reason *string) llm.StopReason {
	if reason == nil {
		return llm.StopEnd
	}
	switch *reason {
	case "length":
		return llm.StopMaxTokens
	case "tool_calls", "function_call":
		return llm.StopToolUse
	case "content_filter":
		return llm.StopRefusal
	}
	return llm.StopEnd
}

func toFinish(s llm.StopReason) *string {
	r := "stop"
	switch s {
	case llm.StopMaxTokens:
		r = "length"
	case llm.StopToolUse:
		r = "tool_calls"
	case llm.StopRefusal:
		r = "content_filter"
	}
	return &r
}

// fromUsage splits cached prompt tokens out of the input count; OpenAI
// counts them in prompt_tokens.
func fromUsage(u *chatUsage) usage.Usage {
	if u == nil {
		return usage.Usage{}
	}
	var cached int64
	if u.PromptTokensDetails != nil {
		cached = u.PromptTokensDetails.CachedTokens
	}
	return usage.Usage{Input: u.PromptTokens - cached, Output: u.CompletionTokens, CacheRead: cached}
}

func toUsage(u usage.Usage) *chatUsage {
	prompt := u.Input + u.CacheRead + u.CacheWrite
	out := &chatUsage{PromptTokens: prompt, CompletionTokens: u.Output, TotalTokens: prompt + u.Output}
	if u.CacheRead > 0 {
		out.PromptTokensDetails = &promptDetails{CachedTokens: u.CacheRead}
	}
	return out
}

// answerMessage is the message of a complete answer; unlike stream
// deltas it always carries content, null when there is only tool calls,
// as OpenAI sends it.
type answerMessage struct {
	Role      string     `json:"role"`
	Content   *string    `json:"content"`
	ToolCalls []toolCall `json:"tool_calls,omitempty"`
}

type answerChoice struct {
	Index        int           `json:"index"`
	Message      answerMessage `json:"message"`
	FinishReason *string       `json:"finish_reason"`
}

// EncodeResponse renders a complete answer as a Chat Completion.
func (Client) EncodeResponse(r *llm.Response) ([]byte, error) {
	msg := answerMessage{Role: "assistant"}
	if text := llm.JoinText(r.Parts); text != "" || !hasToolCalls(r.Parts) {
		msg.Content = &text
	}
	for _, p := range r.Parts {
		if p.Type == llm.PartToolCall {
			msg.ToolCalls = append(msg.ToolCalls, toolCall{ID: p.ID, Type: "function",
				Function: functionCall{Name: p.Name, Arguments: string(llm.ObjectArgs(p.Args))}})
		}
	}
	return json.Marshal(struct {
		ID      string         `json:"id"`
		Object  string         `json:"object"`
		Created int64          `json:"created"`
		Model   string         `json:"model"`
		Choices []answerChoice `json:"choices"`
		Usage   *chatUsage     `json:"usage"`
	}{responseID(r.ID), "chat.completion", time.Now().Unix(), r.Model,
		[]answerChoice{{Message: msg, FinishReason: toFinish(r.Stop)}}, toUsage(r.Usage)})
}

func hasToolCalls(parts []llm.Part) bool {
	for _, p := range parts {
		if p.Type == llm.PartToolCall {
			return true
		}
	}
	return false
}

func responseID(id string) string {
	if id == "" {
		return llm.NewID("chatcmpl-")
	}
	return id
}
