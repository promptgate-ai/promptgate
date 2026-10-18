// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anthropic

import (
	"encoding/json"
	"io"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// NewStreamWriter renders deltas as Messages stream events. Content
// blocks are opened and closed as the kind of delta changes; the stop
// reason and usage go out in message_delta when the stream closes,
// because providers report usage after their stop reason.
func (Client) NewStreamWriter(w io.Writer, req *llm.Request) llm.StreamWriter {
	return &writer{w: w, model: req.Model, open: -1, blocks: map[int]int{}}
}

type writer struct {
	w       io.Writer
	model   string
	started bool
	next    int         // index of the next content block
	open    int         // index of the open block, -1 when none
	text    bool        // the open block is text
	blocks  map[int]int // tool index → block index
	stop    llm.StopReason
	usage   usage.Usage
	buf     []byte // reused for content_block_delta events
}

type startMessage struct {
	ID           string     `json:"id"`
	Type         string     `json:"type"`
	Role         string     `json:"role"`
	Model        string     `json:"model"`
	Content      []block    `json:"content"`
	StopReason   *string    `json:"stop_reason"`
	StopSequence *string    `json:"stop_sequence"`
	Usage        usageBlock `json:"usage"`
}

func (w *writer) Write(d llm.Delta) error {
	switch d.Kind {
	case llm.DeltaStart:
		if d.Model != "" {
			w.model = d.Model
		}
		return w.start(d.ID)
	case llm.DeltaText:
		if d.Text == "" {
			return nil
		}
		if !w.text || w.open < 0 {
			if err := w.openBlock(map[string]any{"type": "text", "text": ""}, true); err != nil {
				return err
			}
		}
		return w.delta(w.open, "text_delta", "text", d.Text)
	case llm.DeltaToolStart:
		if err := w.openBlock(map[string]any{"type": "tool_use", "id": toolID(d.ID), "name": d.Name,
			"input": json.RawMessage("{}")}, false); err != nil {
			return err
		}
		w.blocks[d.Index] = w.open
		return nil
	case llm.DeltaToolArgs:
		idx, ok := w.blocks[d.Index]
		if !ok || d.Text == "" {
			return nil // arguments for a call that never started
		}
		return w.delta(idx, "input_json_delta", "partial_json", d.Text)
	case llm.DeltaStop:
		w.stop = d.Stop
	case llm.DeltaUsage:
		w.usage = d.Usage
	}
	return nil
}

func (w *writer) start(id string) error {
	if w.started {
		return nil
	}
	w.started = true
	return w.event("message_start", map[string]any{"message": startMessage{
		ID: messageID(id), Type: "message", Role: "assistant", Model: w.model, Content: []block{},
		Usage: toUsage(w.usage),
	}})
}

func (w *writer) openBlock(cb map[string]any, text bool) error {
	if err := w.start(""); err != nil {
		return err
	}
	if err := w.closeBlock(); err != nil {
		return err
	}
	w.open, w.text = w.next, text
	w.next++
	return w.event("content_block_start", map[string]any{"index": w.open, "content_block": cb})
}

func (w *writer) closeBlock() error {
	if w.open < 0 {
		return nil
	}
	i := w.open
	w.open = -1
	return w.event("content_block_stop", map[string]any{"index": i})
}

func (w *writer) Close() error {
	if err := w.start(""); err != nil {
		return err
	}
	if err := w.closeBlock(); err != nil {
		return err
	}
	if err := w.event("message_delta", map[string]any{
		"delta": map[string]any{"stop_reason": stopReason(w.stop), "stop_sequence": nil},
		"usage": toUsage(w.usage),
	}); err != nil {
		return err
	}
	return w.event("message_stop", map[string]any{})
}

// delta writes a content_block_delta without encoding/json: it is the
// one event sent per token, so it is built by appending.
func (w *writer) delta(index int, kind, field, text string) error {
	b := append(w.buf[:0], "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":"...)
	b = strconv.AppendInt(b, int64(index), 10)
	b = append(append(append(b, `,"delta":{"type":"`...), kind...), `","`...)
	b = append(append(b, field...), `":`...)
	b = llm.AppendJSONString(b, text)
	b = append(b, "}}\n\n"...)
	w.buf = b
	_, err := w.w.Write(b)
	return err
}

func (w *writer) event(name string, fields map[string]any) error {
	fields["type"] = name
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return sse.Write(w.w, name, b)
}
