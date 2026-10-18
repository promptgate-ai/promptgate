// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package translate

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// BenchmarkStreamEvent is the cost of one streamed text event from an
// OpenAI-format provider to an Anthropic client.
func BenchmarkStreamEvent(b *testing.B) {
	p, _ := Lookup("anthropic", "openai-compatible")
	s := &Session{Pair: p, Req: &llm.Request{Model: "m", Stream: true}, Provider: "x", Model: "m"}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	h := rec.Header().Clone()
	body := s.Rewrite(200, h, rec)
	first := []byte(`data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}` + "\n\n")
	chunk := []byte(`data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"lorem "}}]}` + "\n\n")
	_, _ = body.Write(first)
	rec.Body = nil
	b.ReportAllocs()
	for b.Loop() {
		_, _ = body.Write(chunk)
	}
	_ = body.Close()
	_ = io.Discard
}
