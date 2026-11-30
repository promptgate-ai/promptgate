// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package telemetry turns what PromptGate handles into OpenTelemetry
// data: a span per request, named and described by the OpenTelemetry
// semantic conventions (GenAI, MCP, HTTP), sent by internal/otlp.
package telemetry

import (
	"log/slog"
	"math/rand/v2"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/otlp"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// Tracer is an event observer that exports a span per sampled request.
// Observe only decides the sample and queues the event: reading token
// usage and building the span happen on the tracer's own goroutine.
type Tracer struct {
	exp     *otlp.Exporter
	sample  float64
	cost    func(event.Event) (float64, bool)
	events  chan event.Event
	dropped atomic.Int64
	done    chan struct{}
	once    sync.Once
}

// queueSize bounds the events waiting to become spans.
const queueSize = 8192

// New starts a tracer for cfg (which must be On); cost prices events
// like the request log does.
func New(cfg config.Telemetry, cost func(event.Event) (float64, bool), log *slog.Logger) *Tracer {
	host, _ := os.Hostname()
	exp := otlp.New(otlp.Options{Endpoint: cfg.OTLP.Endpoint, Protocol: cfg.OTLP.Protocol, Headers: cfg.OTLP.Headers, Log: log,
		Resource: otlp.Resource{Attrs: []otlp.Attr{otlp.Str("service.name", cfg.ServiceName),
			otlp.Str("service.version", version.Version), otlp.Str("host.name", host)}},
		Scope: otlp.Scope{Name: "promptgate", Version: version.Version}})
	t := &Tracer{exp: exp, sample: cfg.OTLP.Traces.SampleRate(), cost: cost, events: make(chan event.Event, queueSize),
		done: make(chan struct{})}
	if t.cost == nil {
		t.cost = func(event.Event) (float64, bool) { return 0, false }
	}
	go t.loop()
	return t
}

// Observe queues a finished request for its span; it never blocks.
func (t *Tracer) Observe(e event.Event) {
	if t.sample < 1 && rand.Float64() >= t.sample {
		return
	}
	select {
	case t.events <- e:
	default:
		t.dropped.Add(1)
	}
}

// Stats are the exporter's counters, with events dropped before they
// became spans added to Dropped.
func (t *Tracer) Stats() otlp.Stats {
	s := t.exp.Stats()
	s.Dropped += t.dropped.Load()
	return s
}

// Close exports what is queued, waiting at most timeout for the
// collector.
func (t *Tracer) Close(timeout time.Duration) {
	t.once.Do(func() {
		close(t.events)
		<-t.done
		t.exp.Close(timeout)
	})
}

func (t *Tracer) loop() {
	defer close(t.done)
	for e := range t.events {
		t.exp.Span(t.span(e))
	}
}

// newIDs makes a random trace and span id (W3C: random, not all zero).
func newIDs() (otlp.TraceID, otlp.SpanID) {
	var tid otlp.TraceID
	var sid otlp.SpanID
	for tid.IsZero() || sid.IsZero() {
		a, b, c := rand.Uint64(), rand.Uint64(), rand.Uint64()
		for i := range 8 {
			tid[i], tid[8+i], sid[i] = byte(a>>(8*i)), byte(b>>(8*i)), byte(c>>(8*i))
		}
	}
	return tid, sid
}
