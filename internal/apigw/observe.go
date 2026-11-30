// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
)

// recorder notes the status and size of the answer for the log.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach Flush.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// record emits the request's log event: every request, refused ones
// too. Provider is the API and Model the method; a request for an API
// that doesn't exist is logged without one, so made-up names never
// become metrics labels.
func (g *Gateway) record(c *call, w *recorder, r *http.Request) {
	if g.opts.Observe == nil {
		return
	}
	e := event.Event{Time: c.start, Route: c.rest, Model: r.Method, Surface: event.SurfaceAPI,
		Status: w.status, Bytes: w.bytes, TTFB: c.ttfb, Duration: time.Since(c.start), Err: c.err,
		Guard: c.guard, Saved: c.saved, DrySaved: c.drySaved, Trace: c.trace}
	if c.api.URL != "" {
		e.Provider = c.name
	} else if c.name != "" {
		e.Route = "/" + c.name + c.rest // the name stays visible in the log row
	}
	if e.Route == "" {
		e.Route = "/"
	}
	if c.key != nil {
		e.Key = c.key.Name
		e.User = c.snap.Users.Logged(c.user)
	}
	if e.Status == 0 { // the caller went away before any answer
		e.Status = 499
	}
	g.opts.Observe(e)
}

// admit takes a token of the API's limit (or "*"). The bucket counts
// for every key: it protects the API and its quota, not a share.
func (g *Gateway) admit(w http.ResponseWriter, c *call) bool {
	rule, ok := c.snap.Limits.APIs.For(c.name)
	if !ok {
		return true
	}
	allowed, wait := g.limiter.Take(ratelimit.Key{Scope: ratelimit.ScopeAPI, Name: c.name}, rule.Rule, time.Now())
	if allowed {
		return true
	}
	secs := max(int(math.Ceil(wait.Seconds())), 1)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	c.fail(w, http.StatusTooManyRequests, errRateLimited, "rate limit exceeded for API %s (%s), retry in %ds", c.name, rule.Text, secs)
	return false
}
