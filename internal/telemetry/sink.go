// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package telemetry turns what PromptGate handles into OpenTelemetry
// data — a span per request, a log record per request, the metrics —
// named and described by the OpenTelemetry semantic conventions (GenAI,
// MCP, HTTP), and sends it with internal/otlp.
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
	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/otlp"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// Sink is an event observer for the three signals. Observe only decides
// what a request becomes and queues it: reading token usage and
// building spans and records happen on the sink's own goroutine.
type Sink struct {
	exp          *otlp.Exporter
	traces, logs bool
	sample       float64
	cost         func(event.Event) (float64, bool)
	items        chan item
	dropped      atomic.Int64
	// looped closes when the event goroutine has finished, quit tells
	// the metrics goroutine to push once more, stopped closes when it
	// has.
	looped, quit, stopped chan struct{}
	pushed, failed        atomic.Int64 // metric points
	once                  sync.Once
}

// item is a request with what it becomes.
type item struct {
	e    event.Event
	span bool
}

// queueSize bounds the requests waiting to become spans and records.
const queueSize = 8192

// Options connect a sink.
type Options struct {
	// Cost prices events like the request log does.
	Cost func(event.Event) (float64, bool)
	// Metrics, when set, are pushed every interval.
	Metrics func() (since time.Time, fams []metrics.Family)
	Log     *slog.Logger
}

// New starts a sink for cfg, which must be On.
func New(cfg config.Telemetry, o Options) *Sink {
	host, _ := os.Hostname()
	exp := otlp.New(otlp.Options{Endpoint: cfg.OTLP.Endpoint, Protocol: cfg.OTLP.Protocol, Headers: cfg.OTLP.Headers, Log: o.Log,
		Resource: otlp.Resource{Attrs: []otlp.Attr{otlp.Str("service.name", cfg.ServiceName),
			otlp.Str("service.version", version.Version), otlp.Str("host.name", host)}},
		Scope: otlp.Scope{Name: "promptgate", Version: version.Version}})
	s := &Sink{exp: exp, traces: cfg.Traced(), logs: cfg.LogsOn(), sample: cfg.OTLP.Traces.SampleRate(), cost: o.Cost,
		items: make(chan item, queueSize), looped: make(chan struct{}), quit: make(chan struct{}), stopped: make(chan struct{})}
	if s.cost == nil {
		s.cost = func(event.Event) (float64, bool) { return 0, false }
	}
	go s.loop()
	if cfg.MetricsOn() && o.Metrics != nil {
		go s.pushMetrics(o.Metrics, cfg.OTLP.Metrics.Interval.Std())
	} else {
		close(s.stopped)
	}
	return s
}

// Observe queues a finished request; it never blocks. A request with a
// trace context follows the sampling decision made when it started (the
// caller's, or sample); one without is sampled here. With logs on,
// every request becomes a record, sampled or not.
func (s *Sink) Observe(e event.Event) {
	span := s.traces
	switch {
	case !span:
	case e.Trace != nil:
		span = e.Trace.Sampled
	case s.sample < 1:
		span = rand.Float64() < s.sample
	}
	if !span && !s.logs {
		return
	}
	select {
	case s.items <- item{e, span}:
	default:
		s.dropped.Add(1)
	}
}

// Stats reports each signal for promptgate_otlp_items_total; requests
// dropped before they became spans or records count as dropped spans.
func (s *Sink) Stats() map[string]metrics.OTLPCounts {
	sp, lg := s.exp.Stats(), s.exp.LogStats()
	return map[string]metrics.OTLPCounts{
		"spans":   {Sent: sp.Sent, Dropped: sp.Dropped + s.dropped.Load(), Failed: sp.Failed},
		"logs":    {Sent: lg.Sent, Dropped: lg.Dropped, Failed: lg.Failed},
		"metrics": {Sent: s.pushed.Load(), Failed: s.failed.Load()},
	}
}

// Close exports what is queued, waiting at most timeout for the
// collector, and sends the metrics one last time.
func (s *Sink) Close(timeout time.Duration) {
	s.once.Do(func() {
		close(s.items)
		<-s.looped
		close(s.quit)
		<-s.stopped
		s.exp.Close(timeout)
	})
}

func (s *Sink) loop() {
	for it := range s.items {
		sp := s.span(it.e)
		if it.span {
			s.exp.Span(sp)
			for _, a := range it.e.Extras().Attempts {
				s.exp.Span(attemptSpan(sp, a))
			}
		}
		if s.logs {
			s.exp.Log(record(it.e, sp, it.span))
		}
	}
	close(s.looped)
}
