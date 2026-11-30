// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package telemetry

import (
	"strconv"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/otlp"
)

// span describes one request. Model requests follow the GenAI
// conventions (gen_ai.*), MCP requests the MCP ones (mcp.*), API
// Gateway calls the HTTP ones; PromptGate's own facts go under
// promptgate.*.
func (t *Tracer) span(e event.Event) otlp.Span {
	tid, sid := newIDs()
	s := otlp.Span{Trace: tid, ID: sid, Kind: otlp.KindServer, Start: e.Time, End: e.Time.Add(e.Duration)}
	add := func(a ...otlp.Attr) { s.Attrs = append(s.Attrs, a...) }
	switch e.Surface {
	case event.SurfaceMCP:
		s.Name = strings.TrimSpace(e.Route + " " + e.Model)
		add(otlp.Str("mcp.method.name", e.Route), otlp.Str("promptgate.mcp.server", e.Provider))
		if e.Model != "" {
			add(otlp.Str("gen_ai.tool.name", e.Model))
		}
	case event.SurfaceAPI:
		s.Name = e.Model + " " + e.Provider
		add(otlp.Str("http.request.method", e.Model), otlp.Str("promptgate.api", e.Provider), otlp.Str("url.path", e.Route))
	default:
		op := operation(e.Route)
		s.Name = strings.TrimSpace(op + " " + e.Model)
		add(otlp.Str("gen_ai.operation.name", op), otlp.Str("http.route", e.Route))
		if e.Provider != "" {
			add(otlp.Str("gen_ai.provider.name", e.Provider))
		}
		if e.Model != "" {
			add(otlp.Str("gen_ai.request.model", e.Model))
		}
		if u := e.Usage(); u.Total() > 0 || u.Model != "" {
			if u.Model != "" {
				add(otlp.Str("gen_ai.response.model", u.Model))
			}
			add(otlp.Int("gen_ai.usage.input_tokens", u.Input+u.CacheRead+u.CacheWrite), otlp.Int("gen_ai.usage.output_tokens", u.Output))
			if c := u.CacheRead; c > 0 {
				add(otlp.Int("gen_ai.usage.cache_read.input_tokens", c))
			}
		}
		if usd, ok := t.cost(e); ok {
			add(otlp.Float("promptgate.cost_usd", usd))
		}
		if e.Stream {
			add(otlp.Bool("promptgate.stream", true))
		}
		if e.TTFB > 0 {
			add(otlp.Float("promptgate.ttfb_ms", float64(e.TTFB.Microseconds())/1000))
		}
	}
	if s.Name == "" {
		s.Name = e.Route
	}
	add(otlp.Int("http.response.status_code", int64(e.Status)))
	if e.Key != "" {
		add(otlp.Str("promptgate.key", e.Key))
	}
	if e.User != "" {
		add(otlp.Str("user.id", e.User)) // as logged: hashed with users.log: hashed
	}
	if x := e.Extras(); x.Endpoint != "" {
		add(otlp.Str("promptgate.endpoint", x.Endpoint), otlp.Str("promptgate.endpoint.version", x.EndpointVersion))
		if x.CacheHit {
			add(otlp.Bool("promptgate.cache_hit", true))
		}
	}
	if e.Fallback != "" {
		add(otlp.Str("promptgate.fallback", e.Fallback))
	}
	if e.Guard != "" {
		add(otlp.Str("promptgate.guardrails", e.Guard))
		s.Events = append(s.Events, otlp.SpanEvent{Time: e.Time, Name: "promptgate.guardrails",
			Attrs: []otlp.Attr{otlp.Str("promptgate.findings", e.Guard)}})
	}
	// Server spans: 5xx (and a failure without a status) are errors; a
	// 4xx is the client's, recorded as error.type only.
	if e.Status >= 400 || e.Err != nil {
		add(otlp.Str("error.type", errorType(e)))
	}
	if e.Status >= 500 || e.Status == 0 && e.Err != nil {
		s.Status = otlp.StatusError
		if e.Err != nil {
			s.Message = e.Err.Error()
		}
	}
	return s
}

// operation names a model route as gen_ai.operation.name does.
func operation(route string) string {
	switch {
	case strings.HasSuffix(route, "/chat/completions"), strings.HasSuffix(route, "/messages"),
		strings.HasSuffix(route, "/responses"), strings.Contains(route, "generateContent"):
		return "chat"
	case strings.HasSuffix(route, "/embeddings"):
		return "embeddings"
	case strings.HasSuffix(route, "/completions"):
		return "text_completion"
	}
	return "chat" // AI Gateway endpoints and other model routes
}

func errorType(e event.Event) string {
	if e.Status > 0 {
		return strconv.Itoa(e.Status)
	}
	return "_OTHER"
}
