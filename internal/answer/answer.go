// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package answer reads what a model answers, in the formats clients
// get it: the text and the tool calls of an OpenAI Chat Completions,
// Completions or Responses answer, or of an Anthropic Messages answer —
// whole, or event by event as it streams.
package answer

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/llm/sse"
)

// Format is an answer's wire format.
type Format int

// Formats.
const (
	Chat        Format = iota // OpenAI Chat Completions (and AI Gateway endpoints)
	Completions               // OpenAI Completions
	Responses                 // OpenAI Responses (Codex)
	Anthropic                 // Anthropic Messages (Claude Code)
)

// FormatOf names the format of the answers on an API path; ok is false
// for paths whose answers aren't model text (embeddings, models, token
// counts).
func FormatOf(path string) (Format, bool) {
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		return Chat, true
	case strings.HasSuffix(path, "/completions"):
		return Completions, true
	case strings.HasSuffix(path, "/responses"):
		return Responses, true
	case strings.HasSuffix(path, "/messages"):
		return Anthropic, true
	}
	return 0, false
}

// Strings returns every string value of a buffered answer — text, tool
// call arguments, tool inputs — whatever the format; ids and names come
// along, which no check minds.
func Strings(body []byte) []string {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return nil
	}
	var out []string
	leaves(v, func(s string) { out = append(out, s) })
	return out
}

func leaves(v any, fn func(string)) {
	switch x := v.(type) {
	case string:
		fn(x)
	case []any:
		for _, e := range x {
			leaves(e, fn)
		}
	case map[string]any:
		for _, e := range x {
			leaves(e, fn)
		}
	}
}

// Stream reads an answer as it streams. Feed hands every new fragment
// of text or tool-call arguments to piece, keyed by channel (one per
// choice, content block or output item) so fragments of one string can
// be joined; whole strings (a finished output item) come as channel "".
type Stream struct {
	f      Format
	parser sse.Parser
	// Tool is set once the answer starts a tool call; Text counts the
	// bytes of answer text so far.
	Tool bool
	Text int
}

// NewStream reads a streamed answer of format f.
func NewStream(f Format) *Stream { return &Stream{f: f} }

// Feed reads the next bytes of the stream.
func (s *Stream) Feed(chunk []byte, piece func(channel, text string)) error {
	return s.parser.Feed(chunk, func(ev sse.Event) error {
		s.event(ev, piece)
		return nil
	})
}

func (s *Stream) event(ev sse.Event, piece func(channel, text string)) {
	if len(ev.Data) == 0 || string(ev.Data) == "[DONE]" {
		return
	}
	var m map[string]any
	if json.Unmarshal(ev.Data, &m) != nil {
		return
	}
	text := func(ch, t string) {
		if t != "" {
			s.Text += len(t)
			piece(ch, t)
		}
	}
	tool := func(ch, t string) {
		s.Tool = true
		if t != "" {
			piece(ch, t)
		}
	}
	switch s.f {
	case Chat, Completions:
		for i, c := range list(m["choices"]) {
			ch := strconv.Itoa(int(num(c["index"], float64(i))))
			text("t"+ch, str(c["text"]))
			d, _ := c["delta"].(map[string]any)
			text("t"+ch, str(d["content"]))
			for j, tc := range list(d["tool_calls"]) {
				fn, _ := tc["function"].(map[string]any)
				tool("c"+ch+"."+strconv.Itoa(int(num(tc["index"], float64(j)))), str(fn["arguments"]))
			}
		}
	case Anthropic:
		ch := "b" + strconv.Itoa(int(num(m["index"], 0)))
		switch str(m["type"]) {
		case "content_block_start":
			cb, _ := m["content_block"].(map[string]any)
			if t := str(cb["type"]); t == "tool_use" || t == "server_tool_use" {
				s.Tool = true
				leaves(cb["input"], func(v string) { piece("", v) })
			} else {
				text(ch, str(cb["text"]))
			}
		case "content_block_delta":
			d, _ := m["delta"].(map[string]any)
			switch str(d["type"]) {
			case "text_delta":
				text(ch, str(d["text"]))
			case "input_json_delta":
				tool(ch, str(d["partial_json"]))
			}
		}
	case Responses:
		ch := "o" + strconv.Itoa(int(num(m["output_index"], 0)))
		switch t := str(m["type"]); {
		case t == "response.output_text.delta":
			text(ch+"."+strconv.Itoa(int(num(m["content_index"], 0))), str(m["delta"]))
		case strings.HasSuffix(t, "_arguments.delta") || strings.HasSuffix(t, "_input.delta"):
			tool(ch, str(m["delta"]))
		case t == "response.output_item.added":
			if it, _ := m["item"].(map[string]any); str(it["type"]) != "message" && str(it["type"]) != "reasoning" {
				s.Tool = true
			}
		case t == "response.output_item.done":
			// The finished item whole: also tools that don't stream
			// (local_shell_call's command).
			if it, _ := m["item"].(map[string]any); str(it["type"]) != "reasoning" {
				leaves(it, func(v string) { piece("", v) })
			}
		}
	}
}

func list(v any) []map[string]any {
	a, _ := v.([]any)
	out := make([]map[string]any, 0, len(a))
	for _, e := range a {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func str(v any) string { s, _ := v.(string); return s }

func num(v any, def float64) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return def
}
