// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// DecodeRequest reads a Chat Completions request. Fields that only tune
// OpenAI itself (logprobs, user, store, …) are dropped; content another
// format could not express is an error.
func (Client) DecodeRequest(body []byte) (*llm.Request, error) {
	var in chatRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	if in.N != nil && *in.N > 1 {
		return nil, llm.Unsupported("n > 1", "another provider format")
	}
	req := &llm.Request{
		Model: in.Model, Temperature: in.Temperature, TopP: in.TopP, Seed: in.Seed,
		PresencePenalty: in.PresencePenalty, FrequencyPenalty: in.FrequencyPenalty,
		Stream: in.Stream, StreamUsage: in.StreamOptions != nil && in.StreamOptions.IncludeUsage,
	}
	switch {
	case in.MaxCompletionTokens != nil:
		req.MaxTokens = *in.MaxCompletionTokens
	case in.MaxTokens != nil:
		req.MaxTokens = *in.MaxTokens
	}
	var err error
	if req.Stop, err = stopList(in.Stop); err != nil {
		return nil, err
	}
	if err = decodeMessages(req, in.Messages); err != nil {
		return nil, err
	}
	for _, t := range in.Tools {
		if t.Type != "function" {
			return nil, llm.Unsupported(t.Type+" tools", "another provider format")
		}
		req.Tools = append(req.Tools, llm.Tool{Name: t.Function.Name, Description: t.Function.Description, Schema: t.Function.Parameters})
	}
	if req.ToolChoice, err = toolChoice(in.ToolChoice); err != nil {
		return nil, err
	}
	req.ToolChoice.NoParallel = in.ParallelToolCalls != nil && !*in.ParallelToolCalls
	if f := in.ResponseFormat; f != nil && f.Type != "text" {
		req.Format.JSON = true
		if f.JSONSchema != nil {
			req.Format.Schema, req.Format.Name = f.JSONSchema.Schema, f.JSONSchema.Name
		}
	}
	return req, nil
}

func stopList(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return nil, errors.New("stop must be a string or a list of strings")
	}
	return many, nil
}

func toolChoice(raw json.RawMessage) (llm.ToolChoice, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return llm.ToolChoice{}, nil
	}
	var mode string
	if json.Unmarshal(raw, &mode) == nil {
		switch mode {
		case "auto":
			return llm.ToolChoice{Mode: llm.ToolAuto}, nil
		case "none":
			return llm.ToolChoice{Mode: llm.ToolNone}, nil
		case "required":
			return llm.ToolChoice{Mode: llm.ToolAny}, nil
		}
		return llm.ToolChoice{}, fmt.Errorf("tool_choice %q is not auto, none or required", mode)
	}
	var named struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &named); err != nil || named.Function.Name == "" {
		return llm.ToolChoice{}, errors.New("tool_choice must name a function")
	}
	return llm.ToolChoice{Mode: llm.ToolNamed, Name: named.Function.Name}, nil
}

// decodeMessages folds system messages into req.System and tool
// messages into user messages, the canonical shape.
func decodeMessages(req *llm.Request, msgs []chatMessage) error {
	var system []string
	for i, m := range msgs {
		parts, err := contentParts(m.Content)
		if err != nil {
			return fmt.Errorf("messages[%d]: %w", i, err)
		}
		switch m.Role {
		case "system", "developer":
			system = append(system, llm.JoinText(parts))
		case "user":
			appendParts(req, llm.RoleUser, parts...)
		case "assistant":
			for _, tc := range m.ToolCalls {
				parts = append(parts, llm.Part{Type: llm.PartToolCall, ID: tc.ID, Name: tc.Function.Name,
					Args: llm.ObjectArgs([]byte(tc.Function.Arguments))})
			}
			req.Messages = append(req.Messages, llm.Message{Role: llm.RoleAssistant, Parts: parts})
		case "tool":
			appendParts(req, llm.RoleUser, llm.Part{Type: llm.PartToolResult, ID: m.ToolCallID, Content: parts})
		default:
			return fmt.Errorf("messages[%d]: role %q is not supported", i, m.Role)
		}
	}
	req.System = strings.Join(system, "\n\n")
	return nil
}

// appendParts adds to the last message when it has the same role, so
// consecutive tool results form one user turn.
func appendParts(req *llm.Request, role llm.Role, parts ...llm.Part) {
	if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == role {
		req.Messages[n-1].Parts = append(req.Messages[n-1].Parts, parts...)
		return
	}
	req.Messages = append(req.Messages, llm.Message{Role: role, Parts: parts})
}

func contentParts(raw json.RawMessage) ([]llm.Part, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []llm.Part{{Type: llm.PartText, Text: text}}, nil
	}
	var list []contentPart
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, errors.New("content must be a string or a list of parts")
	}
	parts := make([]llm.Part, 0, len(list))
	for _, p := range list {
		switch {
		case p.Type == "text":
			parts = append(parts, llm.Part{Type: llm.PartText, Text: p.Text})
		case p.Type == "image_url" && p.ImageURL != nil:
			parts = append(parts, llm.ImagePart(p.ImageURL.URL))
		default:
			return nil, llm.Unsupported(p.Type+" content", "another provider format")
		}
	}
	return parts, nil
}
