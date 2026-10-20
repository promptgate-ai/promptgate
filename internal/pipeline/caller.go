// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"context"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/event"
)

// Caller is a request made inside the gateway's own process — the web
// UI's playground and evals. It is carried in the request's context,
// which no client can set over the network, so it opens no way around
// authentication: only code in this process can make such a request.
type Caller struct {
	// Key is who the request counts as: it is logged, rate-limited and
	// charged to budgets under this name like any pg_ key. Nil leaves
	// authentication to the request's own credential.
	Key *auth.Key
	// Observe, when set, also gets the request's event, after the
	// gateway's own observers.
	Observe func(event.Event)
}

type callerKey struct{}

// WithCaller marks ctx as a request from inside the process.
func WithCaller(ctx context.Context, c *Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

func callerOf(ctx context.Context) *Caller {
	c, _ := ctx.Value(callerKey{}).(*Caller)
	return c
}

// emit reports a finished request.
func (h *Engine) emit(x *exchange) {
	h.observe(x.ev)
	if c := callerOf(x.r.Context()); c != nil && c.Observe != nil {
		c.Observe(x.ev)
	}
}
