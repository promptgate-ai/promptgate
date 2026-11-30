// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/cache"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
	"github.com/promptgate-ai/promptgate/internal/session"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

// StatusClientClosed marks requests the client abandoned before the
// upstream answered (nginx's 499).
const StatusClientClosed = 499

// Engine runs the pipeline for the routes surfaces register with it.
type Engine struct {
	current func() *snapshot.Snapshot
	fwd     *proxy.Forwarder
	observe event.Observer
	limiter *ratelimit.Limiter // outlives snapshots: reloads keep counters
	budgets *budget.Tracker    // nil: budgets are not enforced
	// sessions outlive snapshots too; sessions.max applies at start.
	sessions *session.Store
	cache    *cache.Cache // sized by cache.max_bytes at start
	stages   []stage
}

// New returns an Engine reading the live snapshot through current.
func New(current func() *snapshot.Snapshot, fwd *proxy.Forwarder, observe event.Observer, opts ...Option) *Engine {
	if observe == nil {
		observe = func(event.Event) {}
	}
	h := &Engine{
		current: current, fwd: fwd, observe: observe, limiter: ratelimit.New(),
		sessions: session.New(current().Config.Sessions.Max),
		cache:    cache.New(current().Config.Cache.MaxBytes),
		// Order matters: cheap checks first, body work only for callers
		// that passed authentication, guardrails before any provider is
		// chosen, and rate limits only for requests that would otherwise
		// be served (a refusal costs no token).
		stages: []stage{authenticate, readBody, render, identify, loadSession, applyRoute, resolve, inspect, admit, checkBudget, limit},
	}
	for _, o := range opts {
		o(h)
	}
	return h
}

// Register mounts the routes below prefix ("" or "/" for the root).
func (h *Engine) Register(mux *http.ServeMux, prefix string, routes Routes) {
	prefix = strings.TrimRight(prefix, "/")
	for _, rt := range routes {
		rt.logPath = prefix + rt.path
		mux.HandleFunc(rt.method+" "+prefix+rt.path, func(w http.ResponseWriter, r *http.Request) {
			h.serve(w, r, rt)
		})
	}
}

func (h *Engine) serve(w http.ResponseWriter, r *http.Request, rt route) {
	start := time.Now()
	x := &exchange{w: w, r: r, rt: rt, snap: h.current(), start: start,
		ev: event.Event{Time: start, Route: rt.logPath}}
	if t := x.snap.Config.Telemetry; t.Traced() {
		x.ev.Trace = tracectx.Start(r.Header, t.OTLP.Traces.SampleRate())
	}
	x.cands, x.taken = x.candBuf[:0], x.takenBuf[:0]
	for _, st := range h.stages {
		if rej := st(h, x); rej != nil {
			h.reject(x, rej)
			return
		}
	}
	h.respond(x)
}

// reject answers with PromptGate's own error and still reports the
// request, so refused traffic is as visible as served traffic.
func (h *Engine) reject(x *exchange, rej *rejection) {
	for k, v := range rej.header {
		x.w.Header().Set(k, v)
	}
	writeError(x.w, x.rt.family, rej.status, rej.msg)
	x.ev.Status, x.ev.Err, x.ev.Duration = rej.status, errors.New(rej.msg), time.Since(x.start)
	h.emit(x)
}
