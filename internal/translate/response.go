// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package translate

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
)

// Size caps for buffered bodies: answers can be long; errors are short.
const (
	maxAnswer = 32 << 20
	maxError  = 64 << 10
)

// Rewrite converts the provider's response; it plugs into
// proxy.Target.Rewrite.
func (s *Session) Rewrite(status int, h http.Header, w http.ResponseWriter) io.WriteCloser {
	switch {
	case status < 200 || status > 299:
		return &errorBody{s: s, status: status, w: w}
	case s.Req.Stream && strings.HasPrefix(h.Get("Content-Type"), "text/event-stream"):
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(status)
		return &streamBody{s: s, w: w, rc: http.NewResponseController(w),
			reader: s.Upstream.NewStreamReader(), out: s.Client.NewStreamWriter(w, s.Req)}
	}
	return &answerBody{s: s, status: status, w: w}
}

// streamBody translates event by event and flushes after every chunk
// the provider sent, so tokens reach the client as they arrive.
type streamBody struct {
	s      *Session
	w      io.Writer
	rc     *http.ResponseController
	parser sse.Parser
	reader llm.StreamReader
	out    llm.StreamWriter
	err    error // first write error; the client went away
}

func (b *streamBody) emit(d llm.Delta) {
	b.s.observe(d)
	if b.err == nil {
		b.err = b.out.Write(d)
	}
}

func (b *streamBody) event(ev sse.Event) error {
	if err := b.reader.Read(ev, b.emit); err != nil {
		return err
	}
	return b.err
}

func (b *streamBody) Write(p []byte) (int, error) {
	if err := b.parser.Feed(p, b.event); err != nil {
		return 0, err
	}
	_ = b.rc.Flush()
	return len(p), nil
}

func (b *streamBody) Close() error {
	if err := b.parser.Flush(b.event); err != nil {
		return err
	}
	err := b.out.Close()
	_ = b.rc.Flush()
	return err
}

// buffer collects a body up to a cap.
type buffer struct {
	buf  bytes.Buffer
	over bool
}

func (b *buffer) write(p []byte, limit int) {
	if b.buf.Len()+len(p) > limit {
		b.over = true
		return
	}
	b.buf.Write(p)
}

// answerBody decodes a complete answer and re-encodes it — as JSON, or
// replayed as a stream when the client asked for one.
type answerBody struct {
	s      *Session
	status int
	w      http.ResponseWriter
	buffer
}

func (b *answerBody) Write(p []byte) (int, error) {
	b.write(p, maxAnswer)
	return len(p), nil
}

func (b *answerBody) Close() error {
	if b.over {
		return writeError(b.w, b.s, http.StatusBadGateway, "provider "+b.s.Provider+" sent an answer over 32 MiB")
	}
	r, err := b.s.Upstream.DecodeResponse(b.buf.Bytes())
	if err != nil {
		return writeError(b.w, b.s, http.StatusBadGateway, "provider "+b.s.Provider+" sent an unreadable answer: "+err.Error())
	}
	if r.Model == "" {
		r.Model = b.s.Model
	}
	if b.s.Req.Stream {
		b.w.Header().Set("Content-Type", "text/event-stream")
		b.w.WriteHeader(b.status)
		out := b.s.Client.NewStreamWriter(b.w, b.s.Req)
		var werr error
		replay(r, func(d llm.Delta) {
			b.s.observe(d)
			if werr == nil {
				werr = out.Write(d)
			}
		})
		return errors.Join(werr, out.Close())
	}
	b.s.observe(llm.Delta{Kind: llm.DeltaStart, Model: r.Model})
	b.s.observe(llm.Delta{Kind: llm.DeltaUsage, Usage: r.Usage})
	body, err := b.s.Client.EncodeResponse(r)
	if err != nil {
		return writeError(b.w, b.s, http.StatusBadGateway, err.Error())
	}
	b.w.Header().Set("Content-Type", "application/json")
	b.w.WriteHeader(b.status)
	_, err = b.w.Write(body)
	return err
}

// errorBody passes the provider's status on with its message, in the
// error shape of the client's SDK.
type errorBody struct {
	s      *Session
	status int
	w      http.ResponseWriter
	buffer
}

func (b *errorBody) Write(p []byte) (int, error) {
	b.write(p, maxError)
	return len(p), nil
}

func (b *errorBody) Close() error {
	msg := b.s.Upstream.ErrorMessage(b.buf.Bytes())
	if msg == "" {
		msg = http.StatusText(b.status)
	}
	return writeError(b.w, b.s, b.status, "provider "+b.s.Provider+": "+msg)
}

func writeError(w http.ResponseWriter, s *Session, status int, msg string) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err := w.Write(s.Client.EncodeError(status, msg))
	return err
}
