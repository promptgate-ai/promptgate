// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package anthropic is the Anthropic Messages format on the client
// side: Claude Code and the Anthropic SDKs reaching providers that speak
// another format. Anthropic upstreams are always served byte for byte.
package anthropic

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// Client decodes Messages requests and encodes answers.
type Client struct{}

func init() { llm.RegisterClient("anthropic", Client{}) }

const elsewhere = "another provider format"

type request struct {
	Model         string          `json:"model"`
	System        json.RawMessage `json:"system"`
	Messages      []message       `json:"messages"`
	MaxTokens     int             `json:"max_tokens"`
	Temperature   *float64        `json:"temperature"`
	TopP          *float64        `json:"top_p"`
	TopK          *int            `json:"top_k"`
	StopSequences []string        `json:"stop_sequences"`
	Stream        bool            `json:"stream"`
	Tools         []tool          `json:"tools"`
	ToolChoice    *toolChoice     `json:"tool_choice"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"` // string or blocks
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Source    *source         `json:"source,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"` // tool_result: string or blocks
	IsError   bool            `json:"is_error,omitempty"`
}

type source struct {
	Type      string `json:"type"` // base64 or url
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
	URL       string `json:"url"`
}

type tool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type toolChoice struct {
	Type                   string `json:"type"`
	Name                   string `json:"name"`
	DisableParallelToolUse bool   `json:"disable_parallel_tool_use"`
}

// DecodeRequest reads a Messages request. Prompt-caching marks,
// metadata and extended-thinking settings only matter to Anthropic and
// are dropped; documents and server tools are errors.
func (Client) DecodeRequest(body []byte) (*llm.Request, error) {
	var in request
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	req := &llm.Request{Model: in.Model, MaxTokens: in.MaxTokens, Temperature: in.Temperature,
		TopP: in.TopP, TopK: in.TopK, Stop: in.StopSequences, Stream: in.Stream}
	system, err := blocks(in.System)
	if err != nil {
		return nil, fmt.Errorf("system: %w", err)
	}
	req.System = llm.JoinText(system)
	for i, m := range in.Messages {
		parts, err := blocks(m.Content)
		if err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", i, err)
		}
		role := llm.RoleUser
		if m.Role == "assistant" {
			role = llm.RoleAssistant
		} else if m.Role != "user" {
			return nil, fmt.Errorf("messages[%d]: role %q is not supported", i, m.Role)
		}
		req.Messages = append(req.Messages, llm.Message{Role: role, Parts: parts})
	}
	for _, t := range in.Tools {
		if t.Type != "" && t.Type != "custom" {
			return nil, llm.Unsupported("server tool "+t.Name, elsewhere)
		}
		req.Tools = append(req.Tools, llm.Tool{Name: t.Name, Description: t.Description, Schema: t.InputSchema})
	}
	if c := in.ToolChoice; c != nil {
		req.ToolChoice.NoParallel = c.DisableParallelToolUse
		switch c.Type {
		case "none":
			req.ToolChoice.Mode = llm.ToolNone
		case "any":
			req.ToolChoice.Mode = llm.ToolAny
		case "tool":
			req.ToolChoice.Mode, req.ToolChoice.Name = llm.ToolNamed, c.Name
		}
	}
	return req, nil
}

// blocks decodes a string or a list of content blocks.
func blocks(raw json.RawMessage) ([]llm.Part, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []llm.Part{{Type: llm.PartText, Text: text}}, nil
	}
	var list []block
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, errors.New("content must be a string or a list of blocks")
	}
	parts := make([]llm.Part, 0, len(list))
	for _, b := range list {
		p, keep, err := part(b)
		if err != nil {
			return nil, err
		}
		if keep {
			parts = append(parts, p)
		}
	}
	return parts, nil
}

func part(b block) (llm.Part, bool, error) {
	switch b.Type {
	case "text":
		return llm.Part{Type: llm.PartText, Text: b.Text}, true, nil
	case "image":
		if b.Source == nil {
			return llm.Part{}, false, errors.New("image without source")
		}
		if b.Source.Type == "url" {
			return llm.Part{Type: llm.PartImage, URL: b.Source.URL}, true, nil
		}
		return llm.Part{Type: llm.PartImage, MediaType: b.Source.MediaType, Data: b.Source.Data}, true, nil
	case "tool_use":
		return llm.Part{Type: llm.PartToolCall, ID: b.ID, Name: b.Name, Args: llm.ObjectArgs(b.Input)}, true, nil
	case "tool_result":
		content, err := blocks(b.Content)
		if err != nil {
			return llm.Part{}, false, fmt.Errorf("tool_result: %w", err)
		}
		return llm.Part{Type: llm.PartToolResult, ID: b.ToolUseID, Content: content, IsError: b.IsError}, true, nil
	case "thinking", "redacted_thinking":
		return llm.Part{}, false, nil // signed for Anthropic only
	}
	return llm.Part{}, false, llm.Unsupported(strings.ReplaceAll(b.Type, "_", " ")+" content", elsewhere)
}
