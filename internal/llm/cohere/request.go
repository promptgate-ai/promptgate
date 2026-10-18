// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cohere

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

type request struct {
	Model            string          `json:"model"`
	Messages         []message       `json:"messages"`
	Stream           bool            `json:"stream,omitempty"`
	MaxTokens        int             `json:"max_tokens,omitempty"`
	Temperature      *float64        `json:"temperature,omitempty"`
	P                *float64        `json:"p,omitempty"`
	K                *int            `json:"k,omitempty"`
	StopSequences    []string        `json:"stop_sequences,omitempty"`
	Seed             *int64          `json:"seed,omitempty"`
	FrequencyPenalty *float64        `json:"frequency_penalty,omitempty"`
	PresencePenalty  *float64        `json:"presence_penalty,omitempty"`
	Tools            []tool          `json:"tools,omitempty"`
	ToolChoice       string          `json:"tool_choice,omitempty"`
	ResponseFormat   *responseFormat `json:"response_format,omitempty"`
}

// message is one v2 chat message. Content is a string or a list of
// content parts.
type message struct {
	Role       string     `json:"role"`
	Content    any        `json:"content,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
}

type content struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

type toolCall struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function function `json:"function"`
}

type function struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments"`
}

type tool struct {
	Type     string  `json:"type"`
	Function toolDef `json:"function"`
}

type toolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type responseFormat struct {
	Type       string          `json:"type"`
	JSONSchema json.RawMessage `json:"json_schema,omitempty"`
}

// EncodeRequest builds a POST /v2/chat call for model.
func (Upstream) EncodeRequest(req *llm.Request, model string) (llm.Call, error) {
	out := request{
		Model: model, Stream: req.Stream, MaxTokens: req.MaxTokens,
		Temperature: req.Temperature, P: req.TopP, K: req.TopK, StopSequences: req.Stop,
		Seed: req.Seed, FrequencyPenalty: req.FrequencyPenalty, PresencePenalty: req.PresencePenalty,
	}
	if req.System != "" {
		out.Messages = append(out.Messages, message{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		out.Messages = appendMessage(out.Messages, m)
	}
	var err error
	if out.Tools, out.ToolChoice, err = encodeTools(req.Tools, req.ToolChoice); err != nil {
		return llm.Call{}, err
	}
	if req.Format.JSON {
		out.ResponseFormat = &responseFormat{Type: "json_object", JSONSchema: req.Format.Schema}
	}
	body, err := json.Marshal(out)
	if err != nil {
		return llm.Call{}, err
	}
	return llm.Call{Path: "/chat", Body: body}, nil
}

// appendMessage converts one canonical message. Tool results become
// role "tool" messages ahead of the rest of the user turn; images in
// results, which tool messages can't carry, follow as a user message.
func appendMessage(out []message, m llm.Message) []message {
	if m.Role == llm.RoleAssistant {
		return append(out, assistant(m.Parts))
	}
	var rest, resultImages []llm.Part
	for _, p := range m.Parts {
		if p.Type != llm.PartToolResult {
			rest = append(rest, p)
			continue
		}
		out = append(out, message{Role: "tool", ToolCallID: p.ID,
			Content: []content{{Type: "text", Text: llm.JoinText(p.Content)}}})
		resultImages = append(resultImages, llm.Images(p.Content)...)
	}
	if len(resultImages) > 0 {
		out = append(out, message{Role: "user", Content: userContent(resultImages)})
	}
	if len(rest) > 0 {
		out = append(out, message{Role: "user", Content: userContent(rest)})
	}
	return out
}

// userContent is a plain string for text-only turns, else a part list.
func userContent(parts []llm.Part) any {
	if len(llm.Images(parts)) == 0 {
		return llm.JoinText(parts)
	}
	var cs []content
	for _, p := range parts {
		switch p.Type {
		case llm.PartText:
			cs = append(cs, content{Type: "text", Text: p.Text})
		case llm.PartImage:
			cs = append(cs, content{Type: "image_url", ImageURL: &imageURL{URL: llm.DataURL(p)}})
		}
	}
	return cs
}

func assistant(parts []llm.Part) message {
	m := message{Role: "assistant"}
	if text := llm.JoinText(parts); text != "" {
		m.Content = text
	}
	for _, p := range parts {
		if p.Type == llm.PartToolCall {
			m.ToolCalls = append(m.ToolCalls, toolCall{ID: p.ID, Type: "function",
				Function: function{Name: p.Name, Arguments: string(llm.ObjectArgs(p.Args))}})
		}
	}
	return m
}

// encodeTools maps tools and tool_choice. Cohere can't name a tool, so
// a named choice sends only that tool and requires a call.
func encodeTools(tools []llm.Tool, choice llm.ToolChoice) ([]tool, string, error) {
	mode := ""
	switch choice.Mode {
	case llm.ToolNone:
		mode = "NONE"
	case llm.ToolAny:
		mode = "REQUIRED"
	case llm.ToolNamed:
		mode = "REQUIRED"
		var named []llm.Tool
		for _, t := range tools {
			if t.Name == choice.Name {
				named = append(named, t)
			}
		}
		if len(named) == 0 {
			return nil, "", llm.Unsupported("tool_choice naming unknown tool "+choice.Name, "Cohere")
		}
		tools = named
	}
	var out []tool
	for _, t := range tools {
		out = append(out, tool{Type: "function", Function: toolDef{Name: t.Name, Description: t.Description, Parameters: t.Schema}})
	}
	return out, mode, nil
}
