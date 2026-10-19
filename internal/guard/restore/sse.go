// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package restore

import (
	"bytes"
	"io"
)

// events restores tokens in an event stream. Models write a token in
// pieces — "[[", "EMAIL", "_001", "]]" — one event each, so a token is
// rarely whole in one event. When a string in an event ends with the
// start of a token, the event is held; the next string under the same
// key ("content", "text", "delta", "arguments", …) continues it:
//
//   - together they complete the token: the held piece is removed, the
//     continuation becomes the value, and both events go out;
//   - together they are still a token start: the piece moves on into
//     the newer event, which is held in turn, the older goes out;
//   - otherwise it wasn't a token: everything goes out unchanged.
//
// Events without that key wait behind the held one, in order. The
// format doesn't matter: only JSON strings and their keys are read.
type events struct {
	r    *replacer
	out  io.Writer
	buf  []byte   // an incomplete event
	held [][]byte // complete events, waiting for a continuation
	pend *pending
}

// pending is a token start at the end of a string in held[ev].
type pending struct {
	ev         int
	start, end int
	key        string
}

// maxHeld bounds the wait: a token start followed by this many events
// without a continuation was no token.
const maxHeld = 64

func (e *events) feed(p []byte) error {
	e.buf = append(e.buf, p...)
	for {
		n := eventEnd(e.buf)
		if n < 0 {
			return nil
		}
		ev := append([]byte(nil), e.buf[:n]...)
		e.buf = append(e.buf[:0], e.buf[n:]...)
		if err := e.event(ev); err != nil {
			return err
		}
	}
}

func (e *events) close() error {
	if len(e.buf) > 0 {
		e.held = append(e.held, e.r.replaceAll(nil, e.buf))
		e.buf = nil
	}
	e.pend = nil
	return e.release()
}

func (e *events) event(ev []byte) error {
	ev = e.r.replaceAll(nil, ev)
	if p := e.pend; p != nil {
		s, end, ok := firstValue(ev, p.key)
		if !ok {
			e.held = append(e.held, ev)
			if len(e.held) > maxHeld {
				e.pend = nil
				return e.release()
			}
			return nil
		}
		piece := e.held[p.ev][p.start:p.end]
		combined := append(append([]byte(nil), piece...), ev[s:end]...)
		if t, ok := e.r.tokenAt(combined); ok {
			e.held[p.ev] = splice(e.held[p.ev], p.start, p.end, nil)
			ev = splice(ev, s, s+len(t)-len(piece), e.r.values[t])
		} else if e.r.prefixOf(combined) {
			e.held[p.ev] = splice(e.held[p.ev], p.start, p.end, nil)
			ev = splice(ev, s, end, combined)
			e.pend = nil
			if err := e.release(); err != nil {
				return err
			}
			e.pend = &pending{ev: 0, start: s, end: s + len(combined), key: p.key}
			e.held = append(e.held, ev)
			return nil
		}
		e.pend = nil
		if err := e.release(); err != nil {
			return err
		}
	}
	if key, s, n, ok := e.lastPartial(ev); ok {
		e.pend = &pending{ev: len(e.held), start: s, end: s + n, key: key}
		e.held = append(e.held, ev)
		return nil
	}
	e.held = append(e.held, ev)
	return e.release()
}

func (e *events) release() error {
	for i, ev := range e.held {
		if _, err := e.out.Write(ev); err != nil {
			e.held = e.held[:0]
			return err
		}
		e.held[i] = nil
	}
	e.held = e.held[:0]
	return nil
}

// lastPartial finds the last string value that ends with a token start:
// its key and the start and length of that piece.
func (e *events) lastPartial(ev []byte) (key string, start, n int, ok bool) {
	scanStrings(ev, func(k []byte, s, end int) bool {
		if p := e.r.partial(ev[s:end]); p > 0 {
			key, start, n, ok = string(k), end-p, p, true
		}
		return true
	})
	return key, start, n, ok
}

// firstValue finds the first string value under key.
func firstValue(ev []byte, key string) (s, end int, ok bool) {
	scanStrings(ev, func(k []byte, vs, ve int) bool {
		if string(k) == key {
			s, end, ok = vs, ve, true
			return false
		}
		return true
	})
	return s, end, ok
}

// scanStrings calls fn for each JSON string value in b with the key it
// belongs to; s:end is the string's content. fn returns false to stop.
func scanStrings(b []byte, fn func(key []byte, s, end int) bool) {
	var key []byte
	for i := 0; ; {
		j := bytes.IndexByte(b[i:], '"')
		if j < 0 {
			return
		}
		s := i + j + 1
		end := s
		for {
			k := bytes.IndexByte(b[end:], '"')
			if k < 0 {
				return
			}
			end += k
			n := 0
			for x := end - 1; x >= s && b[x] == '\\'; x-- {
				n++
			}
			if n%2 == 0 {
				break
			}
			end++
		}
		k := end + 1
		for k < len(b) && (b[k] == ' ' || b[k] == '\t' || b[k] == '\n' || b[k] == '\r') {
			k++
		}
		if k < len(b) && b[k] == ':' {
			key = b[s:end]
		} else if !fn(key, s, end) {
			return
		}
		i = end + 1
	}
}

// eventEnd returns the length of the first complete event in b, with
// its blank-line terminator, or -1.
func eventEnd(b []byte) int {
	n, crlf := bytes.Index(b, []byte("\n\n")), bytes.Index(b, []byte("\r\n\r\n"))
	switch {
	case crlf >= 0 && (n < 0 || crlf < n):
		return crlf + 4
	case n >= 0:
		return n + 2
	}
	return -1
}

func splice(b []byte, from, to int, with []byte) []byte {
	out := make([]byte, 0, len(b)-(to-from)+len(with))
	out = append(out, b[:from]...)
	out = append(out, with...)
	return append(out, b[to:]...)
}
