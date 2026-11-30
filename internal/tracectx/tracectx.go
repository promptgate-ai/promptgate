// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package tracectx is W3C Trace Context for one request: the trace it
// belongs to — the caller's, from a traceparent header, or a new one —
// its own span, whether it is sampled, and the traceparent to send to
// an upstream.
package tracectx

import (
	"encoding/hex"
	"math/rand/v2"
	"net/http"
	"strings"
)

// Context is a request's place in a trace.
type Context struct {
	Trace   [16]byte
	Span    [8]byte // the request's own (server) span
	Parent  [8]byte // the caller's span; zero for a new trace
	Sampled bool
	State   string // tracestate, passed on as it came
}

// Start reads traceparent (and tracestate) from h. A valid one makes the
// request part of the caller's trace and follows its sampling decision;
// otherwise a new trace starts, sampled with probability sample.
func Start(h http.Header, sample float64) *Context {
	c := &Context{Span: NewSpanID()}
	// Canonical names: Get needn't allocate to fold them.
	if tid, parent, flags, ok := parse(h.Get("Traceparent")); ok {
		c.Trace, c.Parent, c.Sampled = tid, parent, flags&1 == 1
		if s := h.Get("Tracestate"); len(s) <= 512 {
			c.State = s
		}
		return c
	}
	for c.Trace == ([16]byte{}) {
		a, b := rand.Uint64(), rand.Uint64()
		for i := range 8 {
			c.Trace[i], c.Trace[8+i] = byte(a>>(8*i)), byte(b>>(8*i))
		}
	}
	c.Sampled = sample >= 1 || sample > 0 && rand.Float64() < sample
	return c
}

// NewSpanID is a random span id, never all zero.
func NewSpanID() [8]byte {
	var s [8]byte
	for s == ([8]byte{}) {
		v := rand.Uint64()
		for i := range 8 {
			s[i] = byte(v >> (8 * i))
		}
	}
	return s
}

// Header is the traceparent for an upstream call made in span span.
func (c *Context) Header(span [8]byte) string {
	flags := "00"
	if c.Sampled {
		flags = "01"
	}
	return "00-" + hex.EncodeToString(c.Trace[:]) + "-" + hex.EncodeToString(span[:]) + "-" + flags
}

// parse reads a version-00 traceparent: 00-<32 hex>-<16 hex>-<2 hex>.
// Later versions are read by their first four fields, as the spec asks.
func parse(v string) (tid [16]byte, parent [8]byte, flags byte, ok bool) {
	// The first four fields, and whether more follow — without the
	// slice Split would allocate on every request.
	var parts [4]string
	n, rest, more := 0, strings.TrimSpace(v), true
	for ; n < len(parts) && more; n++ {
		parts[n], rest, more = strings.Cut(rest, "-")
	}
	if n < 4 || len(parts[0]) != 2 || parts[0] == "ff" || parts[0] == "00" && more {
		return tid, parent, 0, false
	}
	if !lowerHex(parts[0]) || !lowerHex(parts[1]) || !lowerHex(parts[2]) || !lowerHex(parts[3]) ||
		len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return tid, parent, 0, false
	}
	_, _ = hex.Decode(tid[:], []byte(parts[1]))
	_, _ = hex.Decode(parent[:], []byte(parts[2]))
	var f [1]byte
	_, _ = hex.Decode(f[:], []byte(parts[3]))
	if tid == ([16]byte{}) || parent == ([8]byte{}) {
		return tid, parent, 0, false
	}
	return tid, parent, f[0], true
}

func lowerHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return s != ""
}
