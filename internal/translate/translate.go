// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package translate carries one request across formats: it encodes the
// client's canonical request for the provider and rewrites the
// provider's answer — buffered, streamed or an error — into the format
// the client speaks.
package translate

import (
	"fmt"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"

	// Built-in formats register themselves.
	_ "github.com/promptgate-ai/promptgate/internal/llm/anthropic"
	_ "github.com/promptgate-ai/promptgate/internal/llm/cohere"
	_ "github.com/promptgate-ai/promptgate/internal/llm/gemini"
	_ "github.com/promptgate-ai/promptgate/internal/llm/openai"
)

// Pair is a client format and a provider format.
type Pair struct {
	Client   llm.Client
	Upstream llm.Upstream
}

// Lookup returns the formats for a client family and a provider type.
func Lookup(client, providerType string) (Pair, bool) {
	c, ok := llm.ClientFormat(client)
	if !ok {
		return Pair{}, false
	}
	u, ok := llm.UpstreamFormat(providerType)
	return Pair{Client: c, Upstream: u}, ok
}

// Session is one translated attempt. It is not safe for concurrent use.
type Session struct {
	Pair
	Req      *llm.Request
	Provider string // provider name, for error messages
	Model    string // upstream model, reported when the provider doesn't
	used     usage.Usage
}

// Encode builds the provider call for s.Model.
func (s *Session) Encode() (llm.Call, error) {
	call, err := s.Upstream.EncodeRequest(s.Req, s.Model)
	if err != nil {
		return llm.Call{}, fmt.Errorf("provider %s: %w", s.Provider, err)
	}
	return call, nil
}

// Tap reports the usage of the translated answer, once it is complete.
func (s *Session) Tap() *usage.Tap { return usage.Known(s.used) }

// observe keeps the latest cumulative usage and the reported model.
func (s *Session) observe(d llm.Delta) {
	switch d.Kind {
	case llm.DeltaStart:
		if d.Model != "" {
			s.used.Model = d.Model
		}
	case llm.DeltaUsage:
		model := s.used.Model
		s.used = d.Usage
		if s.used.Model == "" {
			s.used.Model = model
		}
	}
}

// replay streams a complete response, for providers that answered a
// stream request with one JSON document.
func replay(r *llm.Response, emit func(llm.Delta)) {
	emit(llm.Delta{Kind: llm.DeltaStart, ID: r.ID, Model: r.Model})
	tool := 0
	for _, p := range r.Parts {
		switch p.Type {
		case llm.PartText:
			emit(llm.Delta{Kind: llm.DeltaText, Text: p.Text})
		case llm.PartToolCall:
			emit(llm.Delta{Kind: llm.DeltaToolStart, Index: tool, ID: p.ID, Name: p.Name})
			emit(llm.Delta{Kind: llm.DeltaToolArgs, Index: tool, Text: string(llm.ObjectArgs(p.Args))})
			tool++
		}
	}
	emit(llm.Delta{Kind: llm.DeltaStop, Stop: r.Stop})
	emit(llm.Delta{Kind: llm.DeltaUsage, Usage: r.Usage})
}
