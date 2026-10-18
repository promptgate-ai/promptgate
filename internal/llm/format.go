// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package llm

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/llm/sse"
)

// Client is a wire format clients speak to PromptGate.
type Client interface {
	DecodeRequest(body []byte) (*Request, error)
	EncodeResponse(r *Response) ([]byte, error)
	// NewStreamWriter writes a streamed answer as server-sent events.
	NewStreamWriter(w io.Writer, req *Request) StreamWriter
	// EncodeError renders an error body in the client's shape.
	EncodeError(status int, msg string) []byte
}

// Upstream is a wire format PromptGate speaks to providers.
type Upstream interface {
	// EncodeRequest builds the provider call for model.
	EncodeRequest(req *Request, model string) (Call, error)
	DecodeResponse(body []byte) (*Response, error)
	NewStreamReader() StreamReader
	// ErrorMessage extracts the human-readable part of an error body.
	ErrorMessage(body []byte) string
}

// Call is an encoded provider request.
type Call struct {
	Path  string // appended to the provider base URL
	Query string // raw query, e.g. alt=sse
	Body  []byte
}

// StreamWriter renders deltas in a client format.
type StreamWriter interface {
	Write(d Delta) error
	// Close ends the stream: it closes open blocks and writes the
	// final stop reason and usage.
	Close() error
}

// StreamReader turns provider events into deltas.
type StreamReader interface {
	Read(ev sse.Event, emit func(Delta)) error
}

// ErrUnsupported marks content a target format can't express; callers
// answer 400 instead of silently dropping it.
var ErrUnsupported = errors.New("cannot be translated")

// Unsupported returns an ErrUnsupported naming what and the format.
func Unsupported(what, format string) error {
	return fmt.Errorf("%s %w to %s", what, ErrUnsupported, format)
}

var (
	mu        sync.RWMutex
	clients   = map[string]Client{}
	upstreams = map[string]Upstream{}
)

// RegisterClient adds a client format under name (a route family such
// as "openai" or "anthropic") — the seam plugins use to add formats.
func RegisterClient(name string, c Client) {
	mu.Lock()
	defer mu.Unlock()
	clients[name] = c
}

// RegisterUpstream adds a provider format under a provider type.
func RegisterUpstream(providerType string, u Upstream) {
	mu.Lock()
	defer mu.Unlock()
	upstreams[providerType] = u
}

// ClientFormat returns the named client format.
func ClientFormat(name string) (Client, bool) {
	mu.RLock()
	defer mu.RUnlock()
	c, ok := clients[name]
	return c, ok
}

// UpstreamFormat returns the format of a provider type.
func UpstreamFormat(providerType string) (Upstream, bool) {
	mu.RLock()
	defer mu.RUnlock()
	u, ok := upstreams[providerType]
	return u, ok
}

// UpstreamTypes lists the registered provider types.
func UpstreamTypes() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(upstreams))
	for t := range upstreams {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
