// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package gemini speaks Google's native Gemini API (generateContent) to
// providers of type gemini. Clients keep their own format; requests and
// answers are translated through the canonical llm model.
package gemini

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// Upstream is the Gemini provider format.
type Upstream struct{}

func init() { llm.RegisterUpstream("gemini", Upstream{}) }

// formatName names Gemini in translation errors.
const formatName = "Gemini"

type request struct {
	Contents          []content         `json:"contents"`
	SystemInstruction *content          `json:"systemInstruction,omitempty"`
	Tools             []toolSet         `json:"tools,omitempty"`
	ToolConfig        *toolConfig       `json:"toolConfig,omitempty"`
	GenerationConfig  *generationConfig `json:"generationConfig,omitempty"`
}

type content struct {
	Role  string `json:"role,omitempty"`
	Parts []part `json:"parts"`
}

type part struct {
	Text             string            `json:"text,omitempty"`
	Thought          bool              `json:"thought,omitempty"`
	InlineData       *blob             `json:"inlineData,omitempty"`
	FileData         *fileData         `json:"fileData,omitempty"`
	FunctionCall     *functionCall     `json:"functionCall,omitempty"`
	FunctionResponse *functionResponse `json:"functionResponse,omitempty"`
}

type blob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type fileData struct {
	MimeType string `json:"mimeType,omitempty"`
	FileURI  string `json:"fileUri"`
}

type functionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type functionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type toolSet struct {
	FunctionDeclarations []functionDeclaration `json:"functionDeclarations"`
}

type functionDeclaration struct {
	Name                 string          `json:"name"`
	Description          string          `json:"description,omitempty"`
	ParametersJSONSchema json.RawMessage `json:"parametersJsonSchema,omitempty"`
}

type toolConfig struct {
	FunctionCallingConfig functionCallingConfig `json:"functionCallingConfig"`
}

type functionCallingConfig struct {
	Mode                 string   `json:"mode"`
	AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
}

type generationConfig struct {
	MaxOutputTokens    int             `json:"maxOutputTokens,omitempty"`
	Temperature        *float64        `json:"temperature,omitempty"`
	TopP               *float64        `json:"topP,omitempty"`
	TopK               *int            `json:"topK,omitempty"`
	StopSequences      []string        `json:"stopSequences,omitempty"`
	PresencePenalty    *float64        `json:"presencePenalty,omitempty"`
	FrequencyPenalty   *float64        `json:"frequencyPenalty,omitempty"`
	Seed               *int64          `json:"seed,omitempty"`
	ResponseMimeType   string          `json:"responseMimeType,omitempty"`
	ResponseJSONSchema json.RawMessage `json:"responseJsonSchema,omitempty"`
}

// EncodeRequest builds a generateContent (or streamGenerateContent) call.
func (Upstream) EncodeRequest(req *llm.Request, model string) (llm.Call, error) {
	model = strings.TrimPrefix(model, "models/")
	call := llm.Call{Path: "/models/" + url.PathEscape(model) + ":generateContent"}
	if req.Stream {
		call.Path, call.Query = "/models/"+url.PathEscape(model)+":streamGenerateContent", "alt=sse"
	}
	contents, err := encodeMessages(req.Messages)
	if err != nil {
		return llm.Call{}, err
	}
	out := request{Contents: contents, Tools: encodeTools(req.Tools),
		ToolConfig: encodeToolChoice(req.ToolChoice), GenerationConfig: encodeConfig(req)}
	if req.System != "" {
		out.SystemInstruction = &content{Parts: []part{{Text: req.System}}}
	}
	call.Body, err = json.Marshal(out)
	return call, err
}

// encodeMessages maps the conversation; consecutive messages of the same
// role share one content, which Gemini prefers over repeated roles.
func encodeMessages(msgs []llm.Message) ([]content, error) {
	names := llm.ToolNames(msgs)
	out := make([]content, 0, len(msgs))
	for _, m := range msgs {
		role := "user"
		if m.Role == llm.RoleAssistant {
			role = "model"
		}
		parts, err := encodeParts(m.Parts, names)
		if err != nil {
			return nil, err
		}
		if len(parts) == 0 {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Parts = append(out[n-1].Parts, parts...)
			continue
		}
		out = append(out, content{Role: role, Parts: parts})
	}
	return out, nil
}

func encodeParts(parts []llm.Part, names map[string]string) ([]part, error) {
	out := make([]part, 0, len(parts))
	for _, p := range parts {
		switch p.Type {
		case llm.PartText:
			if p.Text != "" {
				out = append(out, part{Text: p.Text})
			}
		case llm.PartImage:
			out = append(out, imagePart(p))
		case llm.PartToolCall:
			out = append(out, part{FunctionCall: &functionCall{Name: p.Name, Args: llm.ObjectArgs(p.Args)}})
		case llm.PartToolResult:
			name, ok := names[p.ID]
			if !ok {
				return nil, llm.Unsupported("a tool result for unknown call "+p.ID, formatName)
			}
			key := "content"
			if p.IsError {
				key = "error"
			}
			out = append(out, part{FunctionResponse: &functionResponse{Name: name,
				Response: map[string]any{key: llm.JoinText(p.Content)}}})
			for _, img := range llm.Images(p.Content) {
				out = append(out, imagePart(img))
			}
		}
	}
	return out, nil
}

func imagePart(p llm.Part) part {
	if p.URL != "" {
		return part{FileData: &fileData{MimeType: p.MediaType, FileURI: p.URL}}
	}
	return part{InlineData: &blob{MimeType: p.MediaType, Data: p.Data}}
}

func encodeTools(tools []llm.Tool) []toolSet {
	if len(tools) == 0 {
		return nil
	}
	decls := make([]functionDeclaration, len(tools))
	for i, t := range tools {
		decls[i] = functionDeclaration{Name: t.Name, Description: t.Description}
		if len(t.Schema) > 0 {
			decls[i].ParametersJSONSchema = t.Schema
		}
	}
	return []toolSet{{FunctionDeclarations: decls}}
}

func encodeToolChoice(c llm.ToolChoice) *toolConfig {
	var cfg functionCallingConfig
	switch c.Mode {
	case llm.ToolNone:
		cfg.Mode = "NONE"
	case llm.ToolAny:
		cfg.Mode = "ANY"
	case llm.ToolNamed:
		cfg.Mode, cfg.AllowedFunctionNames = "ANY", []string{c.Name}
	default:
		return nil // AUTO is Gemini's default
	}
	return &toolConfig{FunctionCallingConfig: cfg}
}

func encodeConfig(r *llm.Request) *generationConfig {
	g := generationConfig{MaxOutputTokens: r.MaxTokens, Temperature: r.Temperature, TopP: r.TopP,
		TopK: r.TopK, StopSequences: r.Stop, PresencePenalty: r.PresencePenalty,
		FrequencyPenalty: r.FrequencyPenalty, Seed: r.Seed}
	if r.Format.JSON || len(r.Format.Schema) > 0 {
		g.ResponseMimeType = "application/json"
		g.ResponseJSONSchema = r.Format.Schema
	}
	if isZero(g) {
		return nil
	}
	return &g
}

func isZero(g generationConfig) bool {
	return g.MaxOutputTokens == 0 && g.Temperature == nil && g.TopP == nil && g.TopK == nil &&
		len(g.StopSequences) == 0 && g.PresencePenalty == nil && g.FrequencyPenalty == nil &&
		g.Seed == nil && g.ResponseMimeType == ""
}
