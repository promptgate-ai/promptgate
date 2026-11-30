// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package event defines the record every surface emits per request and
// the observer contract sinks (console, request log, metrics) implement.
package event

import (
	"time"

	"github.com/promptgate-ai/promptgate/internal/tracectx"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// Event describes one handled request.
type Event struct {
	Time     time.Time
	Route    string
	Provider string
	// Preset is the catalogue entry of the provider; it keys pricing.
	Preset string
	Model  string
	Key    string // pg_ key name; empty for passthrough
	// User is the end user the request is for, as logged: the id or,
	// with users.log: hashed, its keyed hash; empty when none was named.
	User string
	// Extra holds what only some requests have — AI Gateway endpoint
	// details and logged bodies — behind a pointer, so the events
	// queued for every sink stay small. Nil when there is nothing.
	Extra  *Extra
	Stream bool
	// Surface is where the request came in: model traffic, MCP or the
	// API Gateway. For MCP, Route is the method, Provider the server,
	// Model the tool, prompt or resource; for the API Gateway, Route is
	// the path below the API, Provider the API, Model the HTTP method.
	Surface  Surface
	Status   int
	Bytes    int64
	TTFB     time.Duration
	Duration time.Duration
	Err      error
	// Fallback lists the attempts that failed before this answer, e.g.
	// "anthropic 529, openai rate-limited"; empty when the first served.
	Fallback string
	// Guard summarises what guardrails found, e.g. "secrets: blocked
	// aws_access_key; pii: masked email×2"; empty when nothing was.
	Guard string
	// Saved is what the token saver removed from the request, in bytes;
	// DrySaved what it would have removed in log (dry-run) mode.
	Saved, DrySaved int64
	// Tap holds the response's token usage. It is read lazily by sinks,
	// off the request goroutine; nil when nothing was forwarded.
	Tap *usage.Tap
	// Trace is the request's place in a trace; nil while telemetry is
	// off (its calls to providers are Extra.Attempts).
	Trace *tracectx.Context
}

// Attempt is one call to an upstream: the one that answered, or one a
// fallback replaced.
type Attempt struct {
	Span            [8]byte
	Provider, Model string
	Start           time.Time
	Duration        time.Duration
	Status          int    // 0 when it never answered
	Failure         string // why it didn't serve: "529", "unreachable"; empty for the answer
}

// Surface tells model traffic from MCP and API Gateway traffic.
type Surface uint8

// Surfaces.
const (
	SurfaceAI  Surface = iota // agent proxy and AI Gateway: model requests
	SurfaceMCP                // the MCP gateway
	SurfaceAPI                // the API Gateway
)

// String is the surface's name in logs and the request log ("ai",
// "mcp", "api").
func (s Surface) String() string {
	switch s {
	case SurfaceMCP:
		return "mcp"
	case SurfaceAPI:
		return "api"
	}
	return "ai"
}

// Extra is the less common part of an Event.
type Extra struct {
	// Endpoint is the AI Gateway endpoint that served the request, and
	// EndpointVersion its version.
	Endpoint, EndpointVersion string
	// Rule is the endpoint route that picked the model, if any.
	Rule string
	// Session is the endpoint session the request belongs to, if any.
	Session string
	// CacheHit marks an answer served from the endpoint cache: no
	// provider call, no tokens, no cost.
	CacheHit bool
	// RequestBody and ResponseBody are kept with logging.bodies: the
	// request as the provider got it (after guardrails) and its answer
	// as sent, each cut at MaxBody bytes.
	RequestBody, ResponseBody []byte
	// BodiesSealed is set by the request log once it has compressed and
	// encrypted the bodies; they are then opaque.
	BodiesSealed bool
	// Attempts are the calls to providers, for their child spans; kept
	// only while the request is traced.
	Attempts []Attempt
}

// Ext returns e's Extra for writing, creating it on first use.
func (e *Event) Ext() *Extra {
	if e.Extra == nil {
		e.Extra = &Extra{}
	}
	return e.Extra
}

// Extras returns e's Extra for reading; zero values when there is none.
func (e Event) Extras() Extra {
	if e.Extra == nil {
		return Extra{}
	}
	return *e.Extra
}

// MaxBody is the most of a request or response body the log keeps.
const MaxBody = 1 << 20

// Clip returns at most MaxBody bytes of b, copied.
func Clip(b []byte) []byte {
	if len(b) > MaxBody {
		b = b[:MaxBody]
	}
	return append([]byte(nil), b...)
}

// Usage returns the token usage of the response, parsing it on first use.
func (e Event) Usage() usage.Usage {
	if e.Tap == nil {
		return usage.Usage{}
	}
	return e.Tap.Usage()
}

// Observer receives every Event on the request goroutine. It must not
// block: enqueue, don't write.
type Observer func(Event)

// Fanout combines observers; nil entries are skipped.
func Fanout(obs ...Observer) Observer {
	var live []Observer
	for _, o := range obs {
		if o != nil {
			live = append(live, o)
		}
	}
	switch len(live) {
	case 0:
		return func(Event) {}
	case 1:
		return live[0]
	}
	return func(e Event) {
		for _, o := range live {
			o(e)
		}
	}
}
