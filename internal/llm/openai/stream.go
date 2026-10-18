// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"time"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// NewStreamReader decodes chat.completion.chunk events.
func (Upstream) NewStreamReader() llm.StreamReader { return &reader{slots: map[int]slot{}} }

// slot is the tool call a provider index currently refers to.
type slot struct {
	idx int
	id  string
}

type reader struct {
	started bool
	slots   map[int]slot // provider tool index → answer tool
	calls   int          // tool calls started so far
	last    int          // answer index of the latest call
}

func (r *reader) Read(ev sse.Event, emit func(llm.Delta)) error {
	data := bytes.TrimSpace(ev.Data)
	if len(data) == 0 || string(data) == "[DONE]" {
		return nil
	}
	var c chatResponse
	if err := json.Unmarshal(data, &c); err != nil {
		return err
	}
	if !r.started {
		r.started = true
		emit(llm.Delta{Kind: llm.DeltaStart, ID: c.ID, Model: c.Model})
	}
	for _, ch := range c.Choices {
		if ch.Index != 0 || ch.Delta == nil {
			continue
		}
		if t := ch.Delta.Content; t != nil && *t != "" {
			emit(llm.Delta{Kind: llm.DeltaText, Text: *t})
		}
		for _, tc := range ch.Delta.ToolCalls {
			r.toolDelta(tc, emit)
		}
		if ch.FinishReason != nil {
			emit(llm.Delta{Kind: llm.DeltaStop, Stop: fromFinish(ch.FinishReason)})
		}
	}
	if c.Usage != nil {
		emit(llm.Delta{Kind: llm.DeltaUsage, Usage: fromUsage(c.Usage)})
	}
	return nil
}

// toolDelta handles the shapes providers use: an opening fragment with
// id and name followed by argument fragments, the whole call at once,
// several calls reusing index 0, or no index at all.
func (r *reader) toolDelta(tc toolCall, emit func(llm.Delta)) {
	idx := r.last
	pi, hasIndex := -1, tc.Index != nil
	if hasIndex {
		pi = *tc.Index
	}
	s, known := r.slots[pi]
	switch {
	case tc.ID != "" && (!known || s.id != tc.ID), hasIndex && !known, r.calls == 0:
		idx = r.calls
		r.calls++
		r.slots[pi] = slot{idx: idx, id: tc.ID}
		emit(llm.Delta{Kind: llm.DeltaToolStart, Index: idx, ID: tc.ID, Name: tc.Function.Name})
	case known:
		idx = s.idx
	}
	r.last = idx
	if tc.Function.Arguments != "" {
		emit(llm.Delta{Kind: llm.DeltaToolArgs, Index: idx, Text: tc.Function.Arguments})
	}
}

// NewStreamWriter renders deltas as chat.completion.chunk events.
func (Client) NewStreamWriter(w io.Writer, req *llm.Request) llm.StreamWriter {
	return &writer{w: w, created: time.Now().Unix(), model: req.Model, withUsage: req.StreamUsage}
}

type writer struct {
	w         io.Writer
	id, model string
	created   int64
	started   bool
	withUsage bool
	stop      llm.StopReason
	usage     usage.Usage
	prefix    []byte // `data: {"id":…,"model":…,"choices":[{"index":0,"delta":`
	buf       []byte
}

func (w *writer) Write(d llm.Delta) error {
	switch d.Kind {
	case llm.DeltaStart:
		w.id = d.ID
		if d.Model != "" {
			w.model = d.Model
		}
		return w.start()
	case llm.DeltaText:
		if d.Text == "" {
			return nil
		}
		return w.text(d.Text)
	case llm.DeltaToolStart:
		i := d.Index
		return w.chunk(&respMessage{ToolCalls: []toolCall{{Index: &i, ID: d.ID, Type: "function",
			Function: functionCall{Name: d.Name}}}}, nil)
	case llm.DeltaToolArgs:
		i := d.Index
		return w.chunk(&respMessage{ToolCalls: []toolCall{{Index: &i, Function: functionCall{Arguments: d.Text}}}}, nil)
	case llm.DeltaStop:
		w.stop = d.Stop
	case llm.DeltaUsage:
		w.usage = d.Usage
	}
	return nil
}

// start sends the role chunk OpenAI streams open with.
func (w *writer) start() error {
	if w.started {
		return nil
	}
	w.started = true
	if w.id == "" {
		w.id = llm.NewID("chatcmpl-")
	}
	empty := ""
	return w.chunk(&respMessage{Role: "assistant", Content: &empty}, nil)
}

// text writes a content chunk by appending; it is the one event sent
// per token. The constant head of every chunk is built once.
func (w *writer) text(t string) error {
	if err := w.start(); err != nil {
		return err
	}
	if w.prefix == nil {
		w.prefix = append(w.prefix, `data: {"id":`...)
		w.prefix = llm.AppendJSONString(w.prefix, w.id)
		w.prefix = append(w.prefix, `,"object":"chat.completion.chunk","created":`...)
		w.prefix = strconv.AppendInt(w.prefix, w.created, 10)
		w.prefix = append(w.prefix, `,"model":`...)
		w.prefix = llm.AppendJSONString(w.prefix, w.model)
		w.prefix = append(w.prefix, `,"choices":[{"index":0,"delta":`...)
	}
	b := append(append(w.buf[:0], w.prefix...), `{"content":`...)
	b = llm.AppendJSONString(b, t)
	b = append(b, "},\"finish_reason\":null}]}\n\n"...)
	w.buf = b
	_, err := w.w.Write(b)
	return err
}

func (w *writer) Close() error {
	if err := w.start(); err != nil {
		return err
	}
	if err := w.chunk(&respMessage{}, toFinish(w.stop)); err != nil {
		return err
	}
	if w.withUsage {
		if err := w.send(chatResponse{Choices: []chatChoice{}, Usage: toUsage(w.usage)}); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w.w, "data: [DONE]\n\n")
	return err
}

func (w *writer) chunk(delta *respMessage, finish *string) error {
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	return w.send(chatResponse{Choices: []chatChoice{{Delta: delta, FinishReason: finish}}})
}

func (w *writer) send(c chatResponse) error {
	c.ID, c.Object, c.Created, c.Model = w.id, "chat.completion.chunk", w.created, w.model
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return sse.Write(w.w, "", b)
}
