// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/llm/sse"
)

// maxTee bounds how much of an answer is kept for a session.
const maxTee = 4 << 20

// tee passes a response through unchanged and keeps a copy, so the
// answer can join the session after the client got it. Unwrap lets
// http.ResponseController flush the real writer: streams stay streams.
type tee struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
	over   bool
}

func (t *tee) WriteHeader(status int) {
	if t.status == 0 {
		t.status = status
	}
	t.ResponseWriter.WriteHeader(status)
}

func (t *tee) Write(p []byte) (int, error) {
	if t.status == 0 {
		t.status = http.StatusOK
	}
	if t.buf.Len()+len(p) <= maxTee {
		t.buf.Write(p)
	} else {
		t.over = true
	}
	return t.ResponseWriter.Write(p)
}

func (t *tee) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// answer is the assistant message of a successful response, in the
// route's format, or nil when there is none to keep.
func (t *tee) answer(fam Family) json.RawMessage {
	if t.status < 200 || t.status > 299 || t.over {
		return nil
	}
	if strings.HasPrefix(t.Header().Get("Content-Type"), "text/event-stream") {
		text := streamedText(t.buf.Bytes(), fam)
		if text == "" {
			return nil
		}
		raw, _ := json.Marshal(map[string]string{"role": "assistant", "content": text})
		return raw
	}
	if fam == FamilyAnthropic {
		var r struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(t.buf.Bytes(), &r) != nil || r.Content == nil {
			return nil
		}
		raw, _ := json.Marshal(map[string]json.RawMessage{"role": json.RawMessage(`"assistant"`), "content": r.Content})
		return raw
	}
	var r struct {
		Choices []struct {
			Message json.RawMessage `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(t.buf.Bytes(), &r) != nil || len(r.Choices) == 0 || r.Choices[0].Message == nil {
		return nil
	}
	return r.Choices[0].Message
}

// streamedText joins the text deltas of a streamed answer: OpenAI
// choices[0].delta.content, Anthropic content_block_delta text.
func streamedText(stream []byte, fam Family) string {
	var b strings.Builder
	var p sse.Parser
	collect := func(ev sse.Event) error {
		if fam == FamilyAnthropic {
			var d struct {
				Type  string `json:"type"`
				Delta struct {
					Text string `json:"text"`
				} `json:"delta"`
			}
			if json.Unmarshal(ev.Data, &d) == nil && d.Type == "content_block_delta" {
				b.WriteString(d.Delta.Text)
			}
			return nil
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal(ev.Data, &c) == nil && len(c.Choices) > 0 {
			b.WriteString(c.Choices[0].Delta.Content)
		}
		return nil
	}
	_ = p.Feed(stream, collect)
	_ = p.Flush(collect)
	return b.String()
}
