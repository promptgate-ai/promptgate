// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package apigw is the API Gateway surface: plain HTTP APIs behind
// PromptGate keys. A request to <mount>/<api>/<path> goes to the API's
// base URL joined with <path>; the caller's credentials stay behind,
// the API's own (static headers or an OAuth connection) are added, and
// bodies stream through in both directions.
package apigw

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/identity"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

// HeaderRequestID names every API Gateway answer.
const HeaderRequestID = "X-PromptGate-Request-Id"

// Options wire the gateway to the live config.
type Options struct {
	Snapshot func() *snapshot.Snapshot
	Log      *slog.Logger
	// Observe receives one event per request (the request log, console
	// and metrics); may be nil.
	Observe event.Observer
	// Tokens hands out OAuth connections' tokens; nil when the request
	// log (where they live) is off.
	Tokens Tokens
	// GuardLLM lets guardrails that ask a model (pii_contextual, prompt_injection_contextual) do so;
	// nil leaves them to their failure policy.
	GuardLLM func(*snapshot.Snapshot) guard.LLM
	// Events receives operational events (rate limit refusals); may be
	// nil.
	Events *ops.Bus
}

// Tokens is what the gateway needs of the OAuth manager.
type Tokens interface {
	Token(ctx context.Context, name string) (oauth.Token, error)
	Invalidate(name string, rejected oauth.Token)
}

// Gateway serves the API Gateway mount. It is safe for concurrent use.
type Gateway struct {
	opts    Options
	clients *clients
	limiter *ratelimit.Limiter // outlives snapshots: reloads keep counters
}

// New returns a gateway; mount it on surfaces.api_gateway.mount.
func New(o Options) *Gateway {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	g := &Gateway{opts: o, clients: newClients(), limiter: ratelimit.New()}
	g.limiter.OnDeny(o.Events.LimitDenied())
	return g
}

// call is one request on its way through the gateway.
type call struct {
	snap  *snapshot.Snapshot
	name  string
	api   config.API
	key   *auth.Key
	user  identity.User
	id    string // request id
	rest  string // escaped path below the API name: "" or "/…"
	start time.Time
	ttfb  time.Duration // until the API's answer headers
	err   error         // what the log shows; nil when the API answered
	// guard, saved and drySaved are what the guardrails found, both
	// directions, and what the token saver removed.
	guard           string
	saved, drySaved int64
	// trace is the call's place in a trace; nil while telemetry is off.
	trace *tracectx.Context
}

// ServeHTTP answers <mount>/<api>/<path>.
func (g *Gateway) ServeHTTP(rw http.ResponseWriter, r *http.Request) { g.serve(rw, r, nil) }

// ServeAs answers like ServeHTTP for a caller already known — the CLI's
// promptgate apis call — without a pg_ key.
func (g *Gateway) ServeAs(rw http.ResponseWriter, r *http.Request, as *auth.Key) { g.serve(rw, r, as) }

func (g *Gateway) serve(rw http.ResponseWriter, r *http.Request, as *auth.Key) {
	snap := g.opts.Snapshot()
	c := &call{snap: snap, id: newRequestID(), start: time.Now()}
	if t := snap.Config.Telemetry; t.Traced() {
		c.trace = tracectx.Start(r.Header, t.OTLP.Traces.SampleRate())
	}
	w := &recorder{ResponseWriter: rw}
	defer g.record(c, w, r) // also when a cut-off answer panics
	w.Header().Set(HeaderRequestID, c.id)
	mount := snap.Config.Surfaces.APIGateway.Mount
	below, ok := strings.CutPrefix(r.URL.EscapedPath(), mount+"/")
	if !ok {
		c.fail(w, http.StatusNotFound, errNotFound, "no API here: use %s/<api>/<path>", mount)
		return
	}
	c.name, c.rest = below, ""
	if i := strings.IndexByte(below, '/'); i >= 0 {
		c.name, c.rest = below[:i], below[i:]
	}
	api, ok := snap.Config.APIs[c.name]
	if !ok || api.Disabled {
		c.fail(w, http.StatusNotFound, errNotFound, "unknown API %q", c.name)
		return
	}
	c.api = api
	if c.key, ok = as, as != nil; !ok {
		c.key, ok = snap.Keys.Lookup(credential(r))
	}
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="PromptGate"`)
		c.fail(w, http.StatusUnauthorized, errUnauthorized, "send a PromptGate key (pg_…) as Authorization: Bearer")
		return
	}
	if !c.key.AllowsAPI(c.name) {
		c.fail(w, http.StatusForbidden, errForbidden, "key %q may not call API %q", c.key.Name, c.name)
		return
	}
	user, err := snap.Users.From(r.Header, nil, snap.Users.Policy(c.key))
	if err != nil {
		c.fail(w, http.StatusBadRequest, errBadRequest, "%s", err)
		return
	}
	c.user = user
	if !allowsMethod(api, r.Method) {
		w.Header().Set("Allow", strings.Join(methods(api), ", "))
		c.fail(w, http.StatusMethodNotAllowed, errMethod, "%s is not allowed for API %q", r.Method, c.name)
		return
	}
	if level := c.key.Level("api:" + c.name); level != config.AccessFull {
		if class := api.Class(r.Method, c.rest); !level.Permits(class) {
			c.guard = "access: blocked " + string(class)
			c.fail(w, http.StatusForbidden, errForbidden, "access denied: %s %s on API %q %ss, and key %q may only %s (access: %s)",
				r.Method, c.rest, c.name, class, c.key.Name, map[config.AccessLevel]string{config.AccessRead: "read", config.AccessWrite: "read and write"}[level], level)
			return
		}
	}
	target, err := joinTarget(api, c.rest, r.URL.RawQuery)
	if err != nil {
		c.fail(w, http.StatusBadRequest, errBadRequest, "%s", err)
		return
	}
	if !g.admit(w, c) {
		return
	}
	g.forward(w, r, c, target)
}

// credential reads a pg_ key; the API Gateway has no provider keys to
// pass through, so it accepts pg_ keys in every auth mode.
func credential(r *http.Request) string {
	if c := auth.Credential(r.Header); strings.HasPrefix(c, auth.KeyPrefix) {
		return c
	}
	return ""
}

func methods(api config.API) []string {
	if len(api.Methods) == 0 {
		return config.APIMethods
	}
	return api.Methods
}

func allowsMethod(api config.API, m string) bool { return slices.Contains(methods(api), m) }

// clientIP is the caller's address for X-Forwarded-For.
func (c *call) clientIP(r *http.Request) string {
	if a := clientip.From(r, c.snap.TrustedProxies); a.IsValid() {
		return a.String()
	}
	return ""
}

// vars fills {{ key }}, {{ user }} and {{ request_id }}. The user is
// in the form the request log keeps: the id, or its hash with
// users.log: hashed. Writing {{ user }} is the decision to send it, so
// users.forward (the providers' own user fields) doesn't apply.
func (c *call) vars(name string) string {
	switch name {
	case "key":
		return c.key.Name
	case "user":
		return c.snap.Users.Logged(c.user)
	case "request_id":
		return c.id
	}
	return ""
}

func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "req_" + hex.EncodeToString(b[:])
}

// Close drops idle upstream connections.
func (g *Gateway) Close() { g.clients.close() }
