// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"bytes"
	"net/http"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// responder writes the answer to one request: plain JSON, or an SSE
// stream that carries the server's notifications about the request
// (progress, log messages) ahead of the response. The stream opens with
// the first notification, so a call without any stays plain JSON.
type responder struct {
	w   http.ResponseWriter
	sse bool

	mu   sync.Mutex
	open bool // stream started
	done bool // response written; late notifications are dropped
}

// notify relays a server notification; called from the connection's
// reader, possibly after the response.
func (r *responder) notify(m *mcp.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.sse || r.done {
		return
	}
	r.event(m)
}

// send writes one of PromptGate's own messages (a request to the
// agent) ahead of the response, opening the stream; false once the
// response is out.
func (r *responder) send(m *mcp.Message) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return false
	}
	r.event(m)
	return true
}

// finish writes the response.
func (r *responder) finish(resp *mcp.Message, status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	if r.open {
		r.event(resp)
		return
	}
	writeMessage(r.w, resp, status)
}

// event writes one SSE event; r.mu is held.
func (r *responder) event(m *mcp.Message) {
	b, err := m.Encode()
	if err != nil {
		return
	}
	if !r.open {
		h := r.w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		r.w.WriteHeader(http.StatusOK)
		r.open = true
	}
	// Raw values from servers may be pretty-printed. Line breaks in JSON
	// are whitespace, so they become continuation data lines, which the
	// agent joins with "\n" again.
	b = bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("\r"), nil), []byte("\n"), []byte("\ndata: "))
	buf := make([]byte, 0, len(b)+24)
	buf = append(buf, "event: message\ndata: "...)
	buf = append(buf, b...)
	buf = append(buf, "\n\n"...)
	_, _ = r.w.Write(buf)
	_ = http.NewResponseController(r.w).Flush()
}
