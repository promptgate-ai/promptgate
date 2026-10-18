// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cohere

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
)

// streamEvent covers every v2 stream event; the type field says which
// parts are set. Content and tool_calls are objects in deltas but
// arrays in message-start, so they are decoded only where needed.
type streamEvent struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Delta struct {
		Message struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls json.RawMessage `json:"tool_calls"`
		} `json:"message"`
		FinishReason string       `json:"finish_reason"`
		Usage        *usageFields `json:"usage"`
	} `json:"delta"`
}

// NewStreamReader decodes a streamed /v2/chat answer.
func (Upstream) NewStreamReader() llm.StreamReader { return &reader{tool: -1} }

type reader struct {
	tool  int // index of the current tool call, -1 before the first
	calls bool
}

// Read handles one event. Plans, citations and block boundaries carry
// nothing the canonical stream needs.
func (r *reader) Read(ev sse.Event, emit func(llm.Delta)) error {
	var e streamEvent
	if err := json.Unmarshal(ev.Data, &e); err != nil {
		return err
	}
	switch e.Type {
	case "message-start":
		emit(llm.Delta{Kind: llm.DeltaStart, ID: e.ID})
	case "content-delta":
		var c content
		if err := json.Unmarshal(e.Delta.Message.Content, &c); err != nil {
			return err
		}
		if c.Text != "" {
			emit(llm.Delta{Kind: llm.DeltaText, Text: c.Text})
		}
	case "tool-call-start", "tool-call-delta":
		var tc toolCall
		if err := json.Unmarshal(e.Delta.Message.ToolCalls, &tc); err != nil {
			return err
		}
		if e.Type == "tool-call-start" {
			r.tool++
			r.calls = true
			emit(llm.Delta{Kind: llm.DeltaToolStart, Index: r.tool, ID: tc.ID, Name: tc.Function.Name})
		}
		r.args(tc.Function.Arguments, emit)
	case "message-end":
		emit(llm.Delta{Kind: llm.DeltaUsage, Usage: e.Delta.Usage.usage()})
		emit(llm.Delta{Kind: llm.DeltaStop, Stop: stopReason(e.Delta.FinishReason, r.calls)})
	}
	return nil
}

func (r *reader) args(fragment string, emit func(llm.Delta)) {
	if fragment != "" && r.tool >= 0 {
		emit(llm.Delta{Kind: llm.DeltaToolArgs, Index: r.tool, Text: fragment})
	}
}
