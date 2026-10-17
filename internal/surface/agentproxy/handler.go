// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// StatusClientClosed marks requests the client abandoned before the
// upstream answered (nginx's 499).
const StatusClientClosed = 499

// Handler serves the agent-proxy routes.
type Handler struct {
	current func() *snapshot.Snapshot
	fwd     *proxy.Forwarder
	observe event.Observer
	limiter *ratelimit.Limiter // outlives snapshots: reloads keep counters
	budgets *budget.Tracker    // nil: budgets are not enforced
	stages  []stage
}

// New returns a Handler reading the live snapshot through current.
func New(current func() *snapshot.Snapshot, fwd *proxy.Forwarder, observe event.Observer, opts ...Option) *Handler {
	if observe == nil {
		observe = func(event.Event) {}
	}
	h := &Handler{
		current: current, fwd: fwd, observe: observe, limiter: ratelimit.New(),
		// Order matters: cheap checks first, body work only for callers
		// that passed authentication, and rate limits only for requests
		// that would otherwise be served (a refusal costs no token).
		stages: []stage{authenticate, readBody, resolve, authorize, checkBudget, limit, rewrite},
	}
	for _, o := range opts {
		o(h)
	}
	return h
}

// Register mounts every route below prefix ("" or "/" for the root).
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	prefix = strings.TrimRight(prefix, "/")
	for _, rt := range routes {
		mux.HandleFunc(rt.method+" "+prefix+rt.path, func(w http.ResponseWriter, r *http.Request) {
			h.serve(w, r, rt)
		})
	}
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, rt route) {
	start := time.Now()
	x := &exchange{w: w, r: r, rt: rt, snap: h.current(), start: start,
		ev: event.Event{Time: start, Route: rt.path}}
	for _, st := range h.stages {
		if rej := st(h, x); rej != nil {
			h.reject(x, rej)
			return
		}
	}
	h.forward(x)
}

// reject answers with PromptGate's own error and still reports the
// request, so refused traffic is as visible as served traffic.
func (h *Handler) reject(x *exchange, rej *rejection) {
	for k, v := range rej.header {
		x.w.Header().Set(k, v)
	}
	writeError(x.w, x.rt.family, rej.status, rej.msg)
	x.ev.Status, x.ev.Err, x.ev.Duration = rej.status, errors.New(rej.msg), time.Since(x.start)
	h.observe(x.ev)
}

func (h *Handler) forward(x *exchange) {
	p := x.sel.provider
	res, err := h.fwd.Forward(x.w, x.r, proxy.Target{
		Provider: p, Path: x.rt.upstream, RawQuery: x.r.URL.RawQuery, Body: x.body,
		APIKey: x.apiKey, Auth: authScheme(x.rt.family, p),
		OnResponse: func(hdr http.Header) io.Writer {
			x.ev.Tap = usage.NewTap(hdr.Get("Content-Type"))
			return x.ev.Tap
		},
	})
	if res.Status == 0 { // failed before any response byte was written
		if x.r.Context().Err() != nil {
			// The client went away first: nothing to answer, and not the
			// provider's fault. 499 follows the nginx convention.
			x.ev.Status, x.ev.Err, x.ev.Duration = StatusClientClosed, errors.New("client closed request"), time.Since(x.start)
			h.observe(x.ev)
			return
		}
		h.reject(x, reject(http.StatusBadGateway, "provider "+p.Name+" is unreachable"))
		return
	}
	x.ev.Status, x.ev.Bytes, x.ev.TTFB, x.ev.Duration, x.ev.Err = res.Status, res.Bytes, res.TTFB, res.Duration, err
	h.observe(x.ev)
}
