// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package sse parses and writes server-sent events.
package sse

import (
	"bytes"
	"io"
)

// Event is one server-sent event.
type Event struct {
	Name string // the event: field; empty for unnamed events
	Data []byte // data: lines joined by \n
}

// Parser splits a byte stream into events. Feed it chunks in order.
type Parser struct {
	buf  []byte
	name string
	data []byte
	has  bool
}

// Feed consumes p and calls fn for every completed event. Data passed
// to fn is only valid during the call.
func (p *Parser) Feed(chunk []byte, fn func(Event) error) error {
	p.buf = append(p.buf, chunk...)
	rest := p.buf
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSuffix(rest[:i], []byte("\r"))
		rest = rest[i+1:]
		if err := p.line(line, fn); err != nil {
			return err
		}
	}
	p.buf = append(p.buf[:0], rest...)
	return nil
}

// Flush dispatches a final event not followed by a blank line.
func (p *Parser) Flush(fn func(Event) error) error {
	if len(p.buf) > 0 {
		if err := p.line(bytes.TrimSuffix(p.buf, []byte("\r")), fn); err != nil {
			return err
		}
		p.buf = p.buf[:0]
	}
	return p.line(nil, fn)
}

func (p *Parser) line(l []byte, fn func(Event) error) error {
	if len(l) == 0 { // blank line: dispatch
		if !p.has {
			p.name = ""
			return nil
		}
		ev := Event{Name: p.name, Data: p.data}
		p.name, p.data, p.has = "", p.data[:0], false
		return fn(ev)
	}
	if l[0] == ':' {
		return nil // comment
	}
	field, value, _ := bytes.Cut(l, []byte(":"))
	value = bytes.TrimPrefix(value, []byte(" "))
	switch string(field) {
	case "event":
		p.name = string(value)
	case "data":
		if p.has {
			p.data = append(p.data, '\n')
		}
		p.data = append(p.data, value...)
		p.has = true
	}
	return nil
}

// Write writes one event; name may be empty.
func Write(w io.Writer, name string, data []byte) error {
	n := 0
	if name != "" {
		n = len("event: \n") + len(name)
	}
	b := make([]byte, 0, n+len(data)+8)
	if name != "" {
		b = append(append(append(b, "event: "...), name...), '\n')
	}
	b = append(append(append(b, "data: "...), data...), "\n\n"...)
	_, err := w.Write(b)
	return err
}
