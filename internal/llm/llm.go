// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package llm is PromptGate's canonical message model. Wire formats
// (OpenAI Chat, Anthropic Messages, Gemini, Cohere) decode into it and
// encode out of it, so any client format can reach any provider.
//
// Translation is only used when client and provider speak different
// formats; same-format traffic is forwarded byte for byte.
package llm

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/usage"
)

// Role is who wrote a message. System prompts live in Request.System and
// tool results in user messages, as in the Anthropic and Gemini formats.
type Role string

// Roles.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// PartType says which fields of a Part are set.
type PartType uint8

// Part types.
const (
	PartText       PartType = iota // Text
	PartImage                      // MediaType + Data (base64), or URL
	PartToolCall                   // ID, Name, Args
	PartToolResult                 // ID (of the call), Content, IsError
)

// Part is one piece of message content.
type Part struct {
	Type      PartType
	Text      string
	MediaType string // image: e.g. image/png
	Data      string // image: base64
	URL       string // image: http(s) URL
	ID        string // tool call id; for results, the call answered
	Name      string // tool name
	// Args are the call's arguments, a JSON object.
	Args    json.RawMessage
	Content []Part // tool result: text and image parts
	IsError bool   // tool result reports a failure
}

// Message is one turn of the conversation.
type Message struct {
	Role  Role
	Parts []Part
}

// Tool is a function the model may call.
type Tool struct {
	Name, Description string
	// Schema is the JSON Schema of the arguments.
	Schema json.RawMessage
}

// ToolMode restricts tool use.
type ToolMode uint8

// Tool modes.
const (
	ToolAuto  ToolMode = iota // model decides
	ToolNone                  // no tool calls
	ToolAny                   // must call some tool
	ToolNamed                 // must call ToolChoice.Name
)

// ToolChoice is the client's tool_choice.
type ToolChoice struct {
	Mode ToolMode
	Name string
	// NoParallel asks for at most one call per turn.
	NoParallel bool
}

// Format is the requested output format.
type Format struct {
	JSON   bool            // a JSON object
	Schema json.RawMessage // conforming to this JSON Schema, if set
	Name   string          // schema name (OpenAI requires one)
}

// Request is a chat request in canonical form. Optional numbers are nil
// when the client didn't set them.
type Request struct {
	Model      string
	System     string
	Messages   []Message
	Tools      []Tool
	ToolChoice ToolChoice
	Format     Format
	MaxTokens  int
	Temperature, TopP,
	PresencePenalty, FrequencyPenalty *float64
	TopK   *int
	Seed   *int64
	Stop   []string
	Stream bool
	// StreamUsage asks for a usage chunk at the end of an OpenAI stream.
	StreamUsage bool
}

// StopReason is why the model stopped.
type StopReason uint8

// Stop reasons.
const (
	StopEnd       StopReason = iota // natural end of turn
	StopMaxTokens                   // hit the token limit
	StopToolUse                     // wants tool results
	StopSequence                    // hit a stop sequence
	StopRefusal                     // content filter or safety
)

// Response is a complete, non-streamed answer.
type Response struct {
	ID, Model string
	Parts     []Part // text and tool calls
	Stop      StopReason
	Usage     usage.Usage
}

// DeltaKind says which fields of a Delta are set.
type DeltaKind uint8

// Delta kinds.
const (
	DeltaStart     DeltaKind = iota // ID, Model
	DeltaText                       // Text
	DeltaToolStart                  // Index, ID, Name
	DeltaToolArgs                   // Index, Text: a fragment of the JSON arguments
	DeltaStop                       // Stop
	DeltaUsage                      // Usage, cumulative
)

// Delta is one event of a streamed answer.
type Delta struct {
	Kind  DeltaKind
	Index int // tool call index within the answer
	ID    string
	Model string
	Name  string
	Text  string
	Stop  StopReason
	Usage usage.Usage
}
