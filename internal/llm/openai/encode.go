// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// emptySchema stands in for tools declared without parameters.
var emptySchema = json.RawMessage(`{"type":"object","properties":{}}`)

// EncodeRequest renders req for a Chat Completions provider. Streams
// always ask for usage, so spend is known for every request.
func (u Upstream) EncodeRequest(req *llm.Request, model string) (llm.Call, error) {
	out := chatRequest{
		Model: model, Temperature: req.Temperature, TopP: req.TopP, Seed: req.Seed,
		PresencePenalty: req.PresencePenalty, FrequencyPenalty: req.FrequencyPenalty, Stream: req.Stream,
		Messages: encodeMessages(req),
	}
	if req.Stream {
		out.StreamOptions = &streamOptions{IncludeUsage: true}
	}
	if req.MaxTokens > 0 {
		n := req.MaxTokens
		if u.MaxCompletionTokens {
			out.MaxCompletionTokens = &n
		} else {
			out.MaxTokens = &n
		}
	}
	if len(req.Stop) > 0 {
		out.Stop, _ = json.Marshal(req.Stop)
	}
	for _, t := range req.Tools {
		schema := t.Schema
		if len(schema) == 0 {
			schema = emptySchema
		}
		out.Tools = append(out.Tools, chatTool{Type: "function", Function: functionDecl{Name: t.Name, Description: t.Description, Parameters: schema}})
	}
	if len(out.Tools) > 0 {
		out.ToolChoice = encodeToolChoice(req.ToolChoice)
		if req.ToolChoice.NoParallel {
			no := false
			out.ParallelToolCalls = &no
		}
	}
	if f := req.Format; f.JSON {
		out.ResponseFormat = &responseFormat{Type: "json_object"}
		if len(f.Schema) > 0 {
			name := f.Name
			if name == "" {
				name = "response"
			}
			out.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: &jsonSchema{Name: name, Schema: f.Schema}}
		}
	}
	body, err := json.Marshal(out)
	return llm.Call{Path: "/chat/completions", Body: body}, err
}

func encodeToolChoice(c llm.ToolChoice) json.RawMessage {
	switch c.Mode {
	case llm.ToolNone:
		return json.RawMessage(`"none"`)
	case llm.ToolAny:
		return json.RawMessage(`"required"`)
	case llm.ToolNamed:
		b, _ := json.Marshal(map[string]any{"type": "function", "function": map[string]string{"name": c.Name}})
		return b
	}
	return nil
}

func encodeMessages(req *llm.Request) []chatMessage {
	var out []chatMessage
	if req.System != "" {
		out = append(out, chatMessage{Role: "system", Content: jsonString(req.System)})
	}
	for _, m := range req.Messages {
		if m.Role == llm.RoleAssistant {
			out = append(out, assistantMessage(m.Parts))
			continue
		}
		// Tool results become tool messages ahead of the user's own
		// content; images in them follow in a user message, since tool
		// messages carry text only.
		var rest, images []llm.Part
		for _, p := range m.Parts {
			if p.Type != llm.PartToolResult {
				rest = append(rest, p)
				continue
			}
			out = append(out, chatMessage{Role: "tool", ToolCallID: p.ID, Content: jsonString(resultText(p))})
			images = append(images, llm.Images(p.Content)...)
		}
		if len(images) > 0 {
			out = append(out, chatMessage{Role: "user", Content: userContent(images)})
		}
		if len(rest) > 0 {
			out = append(out, chatMessage{Role: "user", Content: userContent(rest)})
		}
	}
	return out
}

// resultText is a tool result as text; failures are marked, since
// Chat Completions has no error flag.
func resultText(p llm.Part) string {
	text := llm.JoinText(p.Content)
	if p.IsError {
		return "Error: " + text
	}
	return text
}

func assistantMessage(parts []llm.Part) chatMessage {
	m := chatMessage{Role: "assistant"}
	if text := llm.JoinText(parts); text != "" {
		m.Content = jsonString(text)
	}
	for _, p := range parts {
		if p.Type == llm.PartToolCall {
			m.ToolCalls = append(m.ToolCalls, toolCall{ID: p.ID, Type: "function",
				Function: functionCall{Name: p.Name, Arguments: string(llm.ObjectArgs(p.Args))}})
		}
	}
	return m
}

// userContent is a plain string for text-only content, else parts.
func userContent(parts []llm.Part) json.RawMessage {
	if len(llm.Images(parts)) == 0 {
		return jsonString(llm.JoinText(parts))
	}
	list := make([]contentPart, 0, len(parts))
	for _, p := range parts {
		switch p.Type {
		case llm.PartText:
			list = append(list, contentPart{Type: "text", Text: p.Text})
		case llm.PartImage:
			list = append(list, contentPart{Type: "image_url", ImageURL: &imageURL{URL: llm.DataURL(p)}})
		}
	}
	b, _ := json.Marshal(list)
	return b
}

func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}
