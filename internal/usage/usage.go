// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package usage reads token counts out of provider responses while they
// stream to the client. A Tap receives a copy of every response chunk; it
// never blocks or alters the bytes the client gets.
//
// Supported shapes (buffered and streamed):
//
//	OpenAI Chat / Completions / Embeddings  usage.prompt_tokens, completion_tokens
//	OpenAI Responses                        usage.input_tokens, output_tokens
//	Anthropic Messages                      usage.input_tokens, output_tokens,
//	                                        cache_read_input_tokens, cache_creation_input_tokens
package usage

import (
	"bytes"
	"encoding/json"
	"sync"
)

// Usage is the token accounting of one response.
type Usage struct {
	Input      int64
	Output     int64
	CacheRead  int64
	CacheWrite int64
	// Model as reported by the provider (may differ from the request).
	Model string
}

// Total returns all billed tokens.
func (u Usage) Total() int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

// maxBuffered caps how much of a non-streamed body is kept for parsing.
const maxBuffered = 4 << 20

// Tap collects usage from a response body fed to it chunk by chunk.
// Write is called by one goroutine; Usage may then be called from any
// number of goroutines (it finalises exactly once).
type Tap struct {
	once sync.Once
	sse  bool
	buf  []byte // buffered body, or the unfinished SSE line
	over bool   // buffered body exceeded maxBuffered
	u    Usage
}

// NewTap returns a Tap for a response with the given Content-Type.
func NewTap(contentType string) *Tap {
	return &Tap{sse: bytes.HasPrefix([]byte(contentType), []byte("text/event-stream"))}
}

// Write implements io.Writer; it never returns an error.
func (t *Tap) Write(p []byte) (int, error) {
	if !t.sse {
		if !t.over {
			if len(t.buf)+len(p) > maxBuffered {
				t.over, t.buf = true, nil
			} else {
				t.buf = append(t.buf, p...)
			}
		}
		return len(p), nil
	}
	data := p
	if len(t.buf) > 0 {
		t.buf = append(t.buf, p...)
		data = t.buf
	}
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		t.line(data[:i])
		data = data[i+1:]
	}
	t.buf = append(t.buf[:0], data...) // keep the partial line
	return len(p), nil
}

// Usage returns what was found. Call it after the body is complete.
func (t *Tap) Usage() Usage {
	t.once.Do(func() {
		if !t.sse && len(t.buf) > 0 {
			t.parse(t.buf)
		}
		t.buf = nil
	})
	return t.u
}

// line handles one SSE line; only data lines mentioning usage or a model
// are decoded, so content deltas cost a single byte scan.
func (t *Tap) line(l []byte) {
	l = bytes.TrimRight(l, "\r")
	payload, ok := bytes.CutPrefix(l, []byte("data:"))
	if !ok {
		return
	}
	payload = bytes.TrimSpace(payload)
	if bytes.Contains(payload, []byte(`"usage"`)) || (t.u.Model == "" && bytes.Contains(payload, []byte(`"model"`))) {
		t.parse(payload)
	}
}

// envelope covers every shape we read: top-level usage/model (OpenAI,
// Anthropic message_delta), message.* (Anthropic message_start) and
// response.* (OpenAI Responses response.completed).
type envelope struct {
	Model    string  `json:"model"`
	Usage    *counts `json:"usage"`
	Message  *inner  `json:"message"`
	Response *inner  `json:"response"`
}

type inner struct {
	Model string  `json:"model"`
	Usage *counts `json:"usage"`
}

type counts struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheRead        int64 `json:"cache_read_input_tokens"`
	CacheWrite       int64 `json:"cache_creation_input_tokens"`
}

func (t *Tap) parse(doc []byte) {
	var e envelope
	if json.Unmarshal(doc, &e) != nil {
		return
	}
	for _, src := range []inner{{e.Model, e.Usage}, deref(e.Message), deref(e.Response)} {
		if src.Model != "" && t.u.Model == "" {
			t.u.Model = src.Model
		}
		if src.Usage != nil {
			t.merge(src.Usage)
		}
	}
}

func deref(i *inner) inner {
	if i == nil {
		return inner{}
	}
	return *i
}

// merge keeps the largest value seen per field: streams report usage
// cumulatively (Anthropic sends input in message_start and output in
// message_delta), so max() is correct and never double-counts.
func (t *Tap) merge(c *counts) {
	t.u.Input = max(t.u.Input, c.PromptTokens, c.InputTokens)
	t.u.Output = max(t.u.Output, c.CompletionTokens, c.OutputTokens)
	t.u.CacheRead = max(t.u.CacheRead, c.CacheRead)
	t.u.CacheWrite = max(t.u.CacheWrite, c.CacheWrite)
}

// Known returns a Tap that reports u; translated responses know their
// usage from decoding and need no parsing.
func Known(u Usage) *Tap {
	t := &Tap{u: u}
	t.once.Do(func() {})
	return t
}
