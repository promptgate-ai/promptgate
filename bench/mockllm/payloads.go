// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mockllm

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Model is the model id the mock reports in every response.
const Model = "mock-1"

// Token is the content emitted per streamed chunk.
const Token = "lorem "

// Usage numbers reported by every response; fixed so cost maths in the
// gateway under test is deterministic.
const (
	PromptTokens     = 12
	CompletionTokens = 20
)

func (s *Server) render() {
	content := strings.Repeat(Token, s.opts.Chunks)

	s.openAIBody = mustJSON(map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion", "created": 0, "model": Model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": content},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{
			"prompt_tokens": PromptTokens, "completion_tokens": CompletionTokens,
			"total_tokens": PromptTokens + CompletionTokens,
		},
	})

	s.openAIChunks = make([][]byte, 0, s.opts.Chunks+1)
	for i := 0; i < s.opts.Chunks; i++ {
		s.openAIChunks = append(s.openAIChunks, sse("", openAIChunk(map[string]any{"content": Token}, nil, nil)))
	}
	s.openAIChunks = append(s.openAIChunks, sse("", openAIChunk(map[string]any{}, "stop", map[string]any{
		"prompt_tokens": PromptTokens, "completion_tokens": CompletionTokens,
		"total_tokens": PromptTokens + CompletionTokens,
	})))
	s.openAIDone = []byte("data: [DONE]\n\n")

	s.anthropicBody = mustJSON(map[string]any{
		"id": "msg_mock", "type": "message", "role": "assistant", "model": Model,
		"content":     []any{map[string]any{"type": "text", "text": content}},
		"stop_reason": "end_turn", "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": PromptTokens, "output_tokens": CompletionTokens},
	})
	s.anthropicChunks = anthropicStream(s.opts.Chunks)
}

func openAIChunk(delta map[string]any, finish any, usage any) map[string]any {
	chunk := map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": Model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
	}
	if usage != nil {
		chunk["usage"] = usage
	}
	return chunk
}

func anthropicStream(chunks int) [][]byte {
	out := [][]byte{
		sse("message_start", map[string]any{"type": "message_start", "message": map[string]any{
			"id": "msg_mock", "type": "message", "role": "assistant", "model": Model, "content": []any{},
			"usage": map[string]any{"input_tokens": PromptTokens, "output_tokens": 0},
		}}),
		sse("content_block_start", map[string]any{
			"type": "content_block_start", "index": 0,
			"content_block": map[string]any{"type": "text", "text": ""},
		}),
	}
	for i := 0; i < chunks; i++ {
		out = append(out, sse("content_block_delta", map[string]any{
			"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "text_delta", "text": Token},
		}))
	}
	return append(out,
		sse("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}),
		sse("message_delta", map[string]any{
			"type":  "message_delta",
			"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil},
			"usage": map[string]any{"output_tokens": CompletionTokens},
		}),
		sse("message_stop", map[string]any{"type": "message_stop"}),
	)
}

// sse renders one Server-Sent Event; an empty event name emits data only.
func sse(event string, payload any) []byte {
	if event == "" {
		return []byte(fmt.Sprintf("data: %s\n\n", mustJSON(payload)))
	}
	return []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", event, mustJSON(payload)))
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("mockllm: static payload not serialisable: %v", err))
	}
	return b
}
