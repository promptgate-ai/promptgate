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
	"sync/atomic"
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
	// http://otel-collector:4318; /v1/traces is appended.
	Endpoint string
	Protocol string            // Protobuf (default) or JSON
	Headers  map[string]string // e.g. Authorization; never logged
	Resource Resource
	Scope    Scope
	Client   *http.Client
	Log      *slog.Logger

	QueueSize  int           // spans buffered before new ones are dropped (8192)
	BatchSize  int           // spans per request (512)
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

// Stats count what an exporter did: spans sent, dropped because the
// queue was full, and given up on after the retries.
type Stats struct{ Sent, Dropped, Failed int64 }

// Exporter sends spans in batches off the request path. Span never
// blocks: when the queue is full, the span is counted and dropped.
type Exporter struct {
	o                     Options
	spans                 chan Span
	sent, dropped, failed atomic.Int64
	ctx                   context.Context // ends retries on Close
	cancel                context.CancelFunc
	done                  chan struct{}
	once                  sync.Once
}

// New starts an exporter; Close flushes and stops it.
func New(o Options) *Exporter {
	o.defaults()
	e := &Exporter{o: o, spans: make(chan Span, o.QueueSize), done: make(chan struct{})}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	go e.loop()
	return e
}

// Span queues a finished span.
func (e *Exporter) Span(s Span) {
	select {
	case e.spans <- s:
	default:
		e.dropped.Add(1)
	}
}

// Stats reports the counters.
func (e *Exporter) Stats() Stats {
	return Stats{e.sent.Load(), e.dropped.Load(), e.failed.Load()}
}

// Close sends what is queued — one try each, no waiting for retries
// beyond timeout — and stops.
func (e *Exporter) Close(timeout time.Duration) {
	e.once.Do(func() {
		close(e.spans)
		t := time.AfterFunc(timeout, e.cancel)
		<-e.done
		t.Stop()
		e.cancel()
	})
}

func (e *Exporter) loop() {
	defer close(e.done)
	batch := make([]Span, 0, e.o.BatchSize)
	tick := time.NewTicker(e.o.FlushEvery)
	defer tick.Stop()
	flush := func() {
		if len(batch) > 0 {
			e.send(batch)
			batch = batch[:0]
		}
	}
	for {
		select {
		case s, ok := <-e.spans:
			if !ok {
				flush()
				return
			}
			if batch = append(batch, s); len(batch) >= e.o.BatchSize {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func (e *Exporter) send(spans []Span) {
	body, ctype := EncodeTraces(e.o.Resource, e.o.Scope, spans), "application/x-protobuf"
	if e.o.Protocol == JSON {
		var err error
		if body, err = EncodeTracesJSON(e.o.Resource, e.o.Scope, spans); err != nil {
			e.failed.Add(int64(len(spans)))
			e.o.Log.Error("OTLP: encoding traces failed", "err", err)
			return
		}
		ctype = "application/json"
	}
	if err := e.post("/v1/traces", ctype, body); err != nil {
		e.failed.Add(int64(len(spans)))
		e.o.Log.Warn("OTLP: traces not delivered", "spans", len(spans), "err", err)
		return
	}
	e.sent.Add(int64(len(spans)))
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
