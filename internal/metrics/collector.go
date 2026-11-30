// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/event"
)

// Options configure a Collector.
type Options struct {
	Buckets   []float64 // latency histogram bounds in seconds
	MaxSeries int       // label combinations per metric
	// UserLabel adds the end user to requests, tokens and cost.
	UserLabel bool
	// Cost prices an event (the function the request log uses).
	Cost func(event.Event) (float64, bool)
	// Budgets, when set, exports the spend of the current day and month.
	Budgets *budget.Tracker
	// Anomalies, when set, lists the endpoint/signal pairs currently
	// anomalous.
	Anomalies func() [][2]string
	// Events, when set, reports operational events published per type
	// and dropped per subscriber.
	Events func() (published, dropped map[string]uint64)
	// Webhooks, when set, reports each webhook's deliveries.
	Webhooks func() map[string]WebhookCounts
	// OTLP, when set, reports the telemetry exporter per signal.
	OTLP func() map[string]OTLPCounts
	Log  *slog.Logger
}

// OTLPCounts are one telemetry signal's items since start.
type OTLPCounts struct{ Sent, Dropped, Failed int64 }

// WebhookCounts are one webhook's deliveries since start and its queue.
type WebhookCounts struct {
	Delivered, Retried, GivenUp, Dropped uint64
	Pending                              int
}

// Collector turns request events into metrics. It is safe for
// concurrent use.
type Collector struct {
	reg       *registry
	cost      func(event.Event) (float64, bool)
	budgets   *budget.Tracker
	anomalies func() [][2]string
	events    func() (published, dropped map[string]uint64)
	webhooks  func() map[string]WebhookCounts
	otlp      func() map[string]OTLPCounts
	users     bool
	queue     chan event.Event
	flush     chan chan struct{}
	done      chan struct{}
	once      sync.Once
	inFlight  atomic.Int64
	start     time.Time
	now       func() time.Time
	m         families
}

// New starts a collector; Close stops it.
func New(o Options) *Collector {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	reg := newRegistry(o.MaxSeries, func(name string) {
		log.Warn("metric has too many label combinations; further ones are counted as _overflow",
			"metric", name, "max_series", o.MaxSeries)
	})
	c := &Collector{reg: reg, cost: o.Cost, budgets: o.Budgets, anomalies: o.Anomalies, events: o.Events, webhooks: o.Webhooks, otlp: o.OTLP, users: o.UserLabel,
		queue: make(chan event.Event, 8192), flush: make(chan chan struct{}),
		done: make(chan struct{}), start: time.Now(), now: time.Now, m: register(reg, o.Buckets, o.UserLabel)}
	go c.loop()
	return c
}

// Observe queues a finished request. When the queue is full it is
// recorded inline rather than dropped.
func (c *Collector) Observe(e event.Event) {
	select {
	case c.queue <- e:
	default:
		c.record(e)
	}
}

// Flush waits until everything queued so far is recorded.
func (c *Collector) Flush() {
	ack := make(chan struct{})
	c.flush <- ack
	<-ack
}

// Close records what is queued and stops the collector.
func (c *Collector) Close() {
	c.once.Do(func() { close(c.queue) })
	<-c.done
}

func (c *Collector) loop() {
	defer close(c.done)
	for {
		select {
		case e, ok := <-c.queue:
			if !ok {
				return
			}
			c.record(e)
		case ack := <-c.flush:
			for n := len(c.queue); n > 0; n-- {
				c.record(<-c.queue)
			}
			close(ack)
		}
	}
}

// record books one event. Usage and cost are computed before the lock.
func (c *Collector) record(e event.Event) {
	switch e.Surface {
	case event.SurfaceMCP:
		c.recordMCP(e)
		return
	case event.SurfaceAPI:
		c.recordAPI(e)
		return
	}
	u := e.Usage()
	usd, priced := 0.0, false
	if c.cost != nil {
		usd, priced = c.cost(e)
	}
	status := statusText(e.Status)
	r, m := c.reg, &c.m
	r.mu.Lock()
	defer r.mu.Unlock()
	var buf [7]string
	r.inc(m.requests, 1, append(c.owner(append(buf[:0], e.Route, e.Provider, e.Model), e), status)...)
	r.observe(m.duration, e.Duration.Seconds(), e.Route, e.Provider)
	if e.TTFB > 0 {
		r.observe(m.ttfb, e.TTFB.Seconds(), e.Route, e.Provider)
	}
	if e.Fallback != "" {
		r.inc(m.fallbacks, 1, e.Route, e.Provider)
		for _, a := range strings.Split(e.Fallback, ", ") {
			prov, reason, _ := strings.Cut(a, " ")
			r.inc(m.attempts, 1, prov, reason)
		}
	}
	if e.Guard != "" {
		recordGuard(r, m.guard, e.Guard)
	}
	if e.Saved > 0 {
		r.inc(m.saved, float64(e.Saved), e.Key, "applied")
	}
	if e.DrySaved > 0 {
		r.inc(m.saved, float64(e.DrySaved), e.Key, "dry_run")
	}
	for _, t := range [...]struct {
		kind string
		n    int64
	}{{"input", u.Input}, {"output", u.Output}, {"cache_read", u.CacheRead}, {"cache_write", u.CacheWrite}} {
		if t.n > 0 {
			r.inc(m.tokens, float64(t.n), append(c.owner(append(buf[:0], e.Provider, e.Model), e), t.kind)...)
		}
	}
	if priced && usd > 0 {
		r.inc(m.cost, usd, c.owner(append(buf[:0], e.Provider, e.Model), e)...)
	}
}

// recordMCP books an MCP gateway request: no tokens, no cost.
func (c *Collector) recordMCP(e event.Event) {
	r, m := c.reg, &c.m
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inc(m.mcpRequests, 1, e.Route, e.Provider, e.Model, e.Key, statusText(e.Status))
	r.observe(m.mcpDuration, e.Duration.Seconds(), e.Route, e.Provider)
	// 502: the server couldn't be reached; 200 or 500 (the server's own
	// error): it answered. Other statuses never got to the server.
	switch {
	case e.Provider == "":
	case e.Status == http.StatusBadGateway:
		r.set(m.mcpUp, 0, e.Provider)
	case e.Status == http.StatusOK || e.Status == http.StatusInternalServerError:
		r.set(m.mcpUp, 1, e.Provider)
	}
	if e.Guard != "" {
		recordGuard(r, m.guard, e.Guard)
	}
}

// owner appends the key label and, with UserLabel, the user label.
func (c *Collector) owner(dst []string, e event.Event) []string {
	if c.users {
		return append(dst, e.Key, e.User)
	}
	return append(dst, e.Key)
}

// statuses caches the label text of every HTTP status code.
var statuses = func() (s [600]string) {
	for i := range s {
		s[i] = strconv.Itoa(i)
	}
	return s
}()

func statusText(code int) string {
	if code >= 0 && code < len(statuses) {
		return statuses[code]
	}
	return strconv.Itoa(code)
}

// recordGuard counts findings from an event's guard summary,
// "secrets: blocked aws_access_key; pii: masked email×2 [pdf]".
func recordGuard(r *registry, f *family, summary string) {
	for _, part := range strings.Split(summary, "; ") {
		if i := strings.LastIndex(part, " ("); i > 0 && strings.HasSuffix(part, ")") {
			part = part[:i] // bytes saved; counted from the event
		}
		if i := strings.LastIndex(part, " ["); i > 0 && strings.HasSuffix(part, "]") {
			part = part[:i] // attachment format; not a label
		}
		name, rest, _ := strings.Cut(part, ": ")
		action, kind, _ := strings.Cut(rest, " ")
		kind, count, _ := strings.Cut(kind, "×")
		n := 1.0
		if c, err := strconv.Atoi(count); err == nil {
			n = float64(c)
		}
		r.inc(f, n, name, action, kind)
	}
}
