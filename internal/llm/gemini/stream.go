// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"bytes"
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
)

// NewStreamReader reads streamGenerateContent?alt=sse, where every event
// is a complete GenerateContentResponse holding the next piece.
func (Upstream) NewStreamReader() llm.StreamReader { return &streamReader{} }

type streamReader struct {
	started bool
	model   string
	tools   int // tool calls seen so far; the next one's index
}

func (s *streamReader) Read(ev sse.Event, emit func(llm.Delta)) error {
	if len(bytes.TrimSpace(ev.Data)) == 0 {
		return nil
	}
	var r response
	if err := json.Unmarshal(ev.Data, &r); err != nil {
		return err
	}
	if !s.started {
		s.started, s.model = true, r.ModelVersion
		id := r.ResponseID
		if id == "" {
			id = llm.NewID("gemini-")
		}
		emit(llm.Delta{Kind: llm.DeltaStart, ID: id, Model: r.ModelVersion})
	}
	if len(r.Candidates) > 0 {
		c := r.Candidates[0]
		for _, p := range c.Content.Parts {
			switch {
			case p.FunctionCall != nil:
				call := toolCall(p.FunctionCall)
				emit(llm.Delta{Kind: llm.DeltaToolStart, Index: s.tools, ID: call.ID, Name: call.Name})
				emit(llm.Delta{Kind: llm.DeltaToolArgs, Index: s.tools, Text: string(call.Args)})
				s.tools++
			case p.Text != "" && !p.Thought:
				emit(llm.Delta{Kind: llm.DeltaText, Text: p.Text})
			}
		}
		if c.FinishReason != "" {
			emit(llm.Delta{Kind: llm.DeltaStop, Stop: stopReason(c.FinishReason, s.tools > 0)})
		}
	} else if r.PromptFeedback != nil && r.PromptFeedback.BlockReason != "" {
		emit(llm.Delta{Kind: llm.DeltaStop, Stop: llm.StopRefusal})
	}
	if r.UsageMetadata != nil {
		emit(llm.Delta{Kind: llm.DeltaUsage, Usage: r.UsageMetadata.usage(s.model)})
	}
	return nil
}
