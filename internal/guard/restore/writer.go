// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package restore

import (
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// Writer wraps the client's ResponseWriter and restores tokens in what
// is written to it — the answer in the client's format, after any
// translation. Close must be called once the answer is complete.
//
// A plain body is rewritten as it streams; only a token cut by a chunk
// boundary waits for the next chunk. An event stream is rewritten event
// by event (see events).
type Writer struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	r       *replacer
	started bool
	stream  bool
	carry   []byte // plain body: a possible token start at the end
	ev      events
}

// NewWriter returns w unchanged when the vault is empty.
func NewWriter(w http.ResponseWriter, v *guard.Vault) http.ResponseWriter {
	if len(v.Pairs()) == 0 {
		return w
	}
	rw := &Writer{w: w, rc: http.NewResponseController(w), r: newReplacer(v)}
	rw.ev.r, rw.ev.out = rw.r, w
	return rw
}

// Header returns the header map of the wrapped writer.
func (rw *Writer) Header() http.Header { return rw.w.Header() }

// WriteHeader drops Content-Length — restored values change the
// length — and picks the mode from the Content-Type.
func (rw *Writer) WriteHeader(status int) {
	if rw.started {
		return
	}
	rw.started = true
	h := rw.w.Header()
	h.Del("Content-Length")
	rw.stream = strings.HasPrefix(h.Get("Content-Type"), "text/event-stream")
	rw.w.WriteHeader(status)
}

func (rw *Writer) Write(p []byte) (int, error) {
	if !rw.started {
		rw.WriteHeader(http.StatusOK)
	}
	if rw.stream {
		return len(p), rw.ev.feed(p)
	}
	data := append(rw.carry, p...)
	cut := len(data) - rw.r.partial(data)
	out := rw.r.replaceAll(nil, data[:cut])
	rw.carry = append(rw.carry[:0:0], data[cut:]...)
	if _, err := rw.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush passes what can be sent to the client now.
func (rw *Writer) Flush() { _ = rw.rc.Flush() }

// Unwrap lets http.ResponseController reach the wrapped writer.
func (rw *Writer) Unwrap() http.ResponseWriter { return rw.w }

// Close writes what was held back: the end of a plain body, held and
// unfinished events. Nothing is lost — text that never became a whole
// token goes out as the model wrote it.
func (rw *Writer) Close() error {
	var err error
	if rw.stream {
		err = rw.ev.close()
	} else if len(rw.carry) > 0 {
		_, err = rw.w.Write(rw.carry)
		rw.carry = nil
	}
	rw.Flush()
	return err
}
