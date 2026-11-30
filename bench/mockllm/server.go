// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package mockllm implements a deterministic, near-zero-overhead LLM
// provider used as the upstream in latency benchmarks. It speaks the
// OpenAI Chat Completions and Anthropic Messages wire formats, both
// buffered and streamed. All response bodies are rendered once at
// construction so the hot path only copies bytes.
package mockllm

import (
	"bytes"
	"io"
	"net/http"
	"time"
)

// Options tunes the simulated provider behaviour.
type Options struct {
	// Chunks is the number of content deltas in a streamed response.
	Chunks int
	// FirstTokenDelay is waited before the first byte of any response,
	// simulating model time-to-first-token. Zero measures pure overhead.
	FirstTokenDelay time.Duration
	// ChunkDelay is waited between two streamed chunks.
	ChunkDelay time.Duration
}

// DefaultOptions returns the settings used for overhead baselines.
func DefaultOptions() Options {
	return Options{Chunks: 20}
}

// Server is an http.Handler serving the mock provider endpoints.
type Server struct {
	opts Options
	mux  *http.ServeMux

	openAIBody   []byte
	openAIChunks [][]byte
	openAIDone   []byte

	anthropicBody   []byte
	anthropicChunks [][]byte
}

// New builds a Server with all response payloads pre-rendered.
func New(opts Options) *Server {
	if opts.Chunks < 1 {
		opts.Chunks = 1
	}
	s := &Server{opts: opts, mux: http.NewServeMux()}
	s.render()
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleOpenAI)
	s.mux.HandleFunc("POST /v1/messages", s.handleAnthropic)
	s.mux.HandleFunc("POST /v1/responses", s.handleResponses)
	s.mux.HandleFunc("GET /v1/models", s.handleModels)
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleOpenAI(w http.ResponseWriter, r *http.Request) {
	streaming, ok := readStreamFlag(w, r)
	if !ok {
		return
	}
	s.waitFirstToken()
	if !streaming {
		writeJSON(w, s.openAIBody)
		return
	}
	s.stream(w, s.openAIChunks, s.openAIDone)
}

func (s *Server) handleAnthropic(w http.ResponseWriter, r *http.Request) {
	streaming, ok := readStreamFlag(w, r)
	if !ok {
		return
	}
	s.waitFirstToken()
	if !streaming {
		writeJSON(w, s.anthropicBody)
		return
	}
	s.stream(w, s.anthropicChunks, nil)
}

// handleResponses answers the Responses API, unstreamed only: enough
// for requests that must pass the gateway (pgfuzz indirect).
func (s *Server) handleResponses(w http.ResponseWriter, r *http.Request) {
	if streaming, ok := readStreamFlag(w, r); !ok {
		return
	} else if streaming {
		http.Error(w, "the mock streams no Responses", http.StatusBadRequest)
		return
	}
	s.waitFirstToken()
	writeJSON(w, []byte(`{"id":"resp_mock","object":"response","status":"completed","model":"`+Model+
		`","output":[{"type":"message","id":"msg_mock","role":"assistant","content":[{"type":"output_text","text":"lorem"}]}],`+
		`"usage":{"input_tokens":12,"output_tokens":1,"total_tokens":13}}`))
}

func (s *Server) handleModels(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, []byte(`{"object":"list","data":[{"id":"`+Model+`","object":"model","owned_by":"mock"}]}`))
}

func (s *Server) waitFirstToken() {
	if s.opts.FirstTokenDelay > 0 {
		time.Sleep(s.opts.FirstTokenDelay)
	}
}

func (s *Server) stream(w http.ResponseWriter, chunks [][]byte, done []byte) {
	flusher, _ := w.(http.Flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	for i, chunk := range chunks {
		if i > 0 && s.opts.ChunkDelay > 0 {
			time.Sleep(s.opts.ChunkDelay)
		}
		if _, err := w.Write(chunk); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	if done != nil {
		_, _ = w.Write(done)
	}
}

// readStreamFlag drains the request body and reports whether the client
// asked for a streamed response. It answers 400 itself on a bad body.
func readStreamFlag(w http.ResponseWriter, r *http.Request) (streaming, ok bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		http.Error(w, `{"error":"unreadable body"}`, http.StatusBadRequest)
		return false, false
	}
	return bytes.Contains(body, []byte(`"stream":true`)) ||
		bytes.Contains(body, []byte(`"stream": true`)), true
}

func writeJSON(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
