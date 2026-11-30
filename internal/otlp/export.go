// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Protocols.
const (
	Protobuf = "http/protobuf"
	JSON     = "http/json"
)

// Options configure an exporter.
type Options struct {
	// Endpoint is the collector's base URL, e.g.
	// http://otel-collector:4318; /v1/traces, /v1/metrics and /v1/logs
	// are appended.
	Endpoint string
	Protocol string            // Protobuf (default) or JSON
	Headers  map[string]string // e.g. Authorization; never logged
	Resource Resource
	Scope    Scope
	Client   *http.Client
	Log      *slog.Logger

	QueueSize  int           // spans (and log records) buffered before new ones are dropped (8192)
	BatchSize  int           // spans (log records) per request (512)
	FlushEvery time.Duration // max delay before a partial batch goes (2s)
	// Retries is how many times a failed request is tried again (5),
	// waiting Backoff, then twice as long each time (1s), or what
	// Retry-After asks for.
	Retries int
	Backoff time.Duration
}

func (o *Options) defaults() {
	if o.Protocol == "" {
		o.Protocol = Protobuf
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.QueueSize <= 0 {
		o.QueueSize = 8192
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 512
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = 2 * time.Second
	}
	if o.Retries < 0 {
		o.Retries = 0
	} else if o.Retries == 0 {
		o.Retries = 5
	}
	if o.Backoff <= 0 {
		o.Backoff = time.Second
	}
	o.Endpoint = strings.TrimSuffix(o.Endpoint, "/")
}

// Stats count what an exporter did with one signal: items sent,
// dropped because the queue was full, and given up on after the
// retries.
type Stats struct{ Sent, Dropped, Failed int64 }

// Exporter sends spans and log records in batches off the request path,
// and metrics when asked. Span and Log never block: when a queue is
// full, the item is counted and dropped.
type Exporter struct {
	o      Options
	spans  *batcher[Span]
	logs   *batcher[LogRecord]
	ctx    context.Context // ends retries on Close
	cancel context.CancelFunc
	once   sync.Once
}

// New starts an exporter; Close flushes and stops it.
func New(o Options) *Exporter {
	o.defaults()
	e := &Exporter{o: o}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.spans = newBatcher(o.QueueSize, o.BatchSize, o.FlushEvery, e.sendSpans)
	e.logs = newBatcher(o.QueueSize, o.BatchSize, o.FlushEvery, e.sendLogs)
	return e
}

// Span queues a finished span.
func (e *Exporter) Span(s Span) { e.spans.add(s) }

// Log queues a log record.
func (e *Exporter) Log(r LogRecord) { e.logs.add(r) }

// Stats reports the span counters; LogStats the log record ones.
func (e *Exporter) Stats() Stats    { return e.spans.stats() }
func (e *Exporter) LogStats() Stats { return e.logs.stats() }

// Close sends what is queued — waiting for retries at most timeout —
// and stops.
func (e *Exporter) Close(timeout time.Duration) {
	e.once.Do(func() {
		t := time.AfterFunc(timeout, e.cancel)
		e.spans.close()
		e.logs.close()
		t.Stop()
		e.cancel()
	})
}

func (e *Exporter) sendSpans(spans []Span) error {
	return e.export("/v1/traces", "traces", len(spans),
		func() []byte { return EncodeTraces(e.o.Resource, e.o.Scope, spans) },
		func() ([]byte, error) { return EncodeTracesJSON(e.o.Resource, e.o.Scope, spans) })
}

func (e *Exporter) sendLogs(recs []LogRecord) error {
	return e.export("/v1/logs", "logs", len(recs),
		func() []byte { return EncodeLogs(e.o.Resource, e.o.Scope, recs) },
		func() ([]byte, error) { return EncodeLogsJSON(e.o.Resource, e.o.Scope, recs) })
}

// Metrics sends one set of metric points now; it returns when the
// collector took them or the retries are spent.
func (e *Exporter) Metrics(ms []Metric) error {
	if len(ms) == 0 {
		return nil
	}
	return e.export("/v1/metrics", "metrics", len(ms),
		func() []byte { return EncodeMetrics(e.o.Resource, e.o.Scope, ms) },
		func() ([]byte, error) { return EncodeMetricsJSON(e.o.Resource, e.o.Scope, ms) })
}

// export encodes in the configured protocol and posts.
func (e *Exporter) export(path, what string, n int, pbuf func() []byte, js func() ([]byte, error)) error {
	body, ctype := []byte(nil), "application/x-protobuf"
	if e.o.Protocol == JSON {
		var err error
		if body, err = js(); err != nil {
			e.o.Log.Error("OTLP: encoding failed", "signal", what, "err", err)
			return err
		}
		ctype = "application/json"
	} else {
		body = pbuf()
	}
	if err := e.post(path, ctype, body); err != nil {
		e.o.Log.Warn("OTLP: not delivered", "signal", what, "items", n, "err", err)
		return err
	}
	return nil
}

// post sends one gzipped request, retrying what the OTLP spec calls
// retryable: 429, 502, 503, 504 and failed connections.
func (e *Exporter) post(path, ctype string, body []byte) error {
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(body)
	_ = zw.Close()
	wait := e.o.Backoff
	for attempt := 0; ; attempt++ {
		retry, after, err := e.try(path, ctype, zipped.Bytes())
		if err == nil || !retry || attempt >= e.o.Retries {
			return err
		}
		if after > 0 {
			wait = after
		}
		select {
		case <-e.ctx.Done():
			return fmt.Errorf("%w (stopping)", err)
		case <-time.After(wait):
		}
		wait *= 2
	}
}

func (e *Exporter) try(path, ctype string, body []byte) (retry bool, after time.Duration, err error) {
	req, err := http.NewRequestWithContext(e.ctx, http.MethodPost, e.o.Endpoint+path, bytes.NewReader(body))
	if err != nil {
		return false, 0, err
	}
	for k, v := range e.o.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("Content-Encoding", "gzip")
	res, err := e.o.Client.Do(req)
	if err != nil {
		return !errors.Is(err, context.Canceled), 0, err
	}
	defer res.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return false, 0, nil
	case res.StatusCode == 429, res.StatusCode == 502, res.StatusCode == 503, res.StatusCode == 504:
		if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
			after = time.Duration(s) * time.Second
		}
		return true, after, fmt.Errorf("collector answered %d", res.StatusCode)
	}
	return false, 0, fmt.Errorf("collector answered %d: %s", res.StatusCode, bytes.TrimSpace(msg))
}
