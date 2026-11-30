// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"errors"
	"strconv"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

// traceAttempt gives an upstream call its own span of the request's
// trace: a new span id, sent as traceparent. Without telemetry it does
// nothing and the client's traceparent passes through as before.
func (x *exchange) traceAttempt(t *proxy.Target) (span [8]byte) {
	tr := x.ev.Trace
	if tr == nil {
		return span
	}
	span = tracectx.NewSpanID()
	t.Traceparent, t.Tracestate = tr.Header(span), tr.State
	return span
}

// recordAttempt notes an upstream call for its child span: when it
// started (offset from the request's start), how long it took, and why
// it didn't serve, if it didn't.
func (x *exchange) recordAttempt(span [8]byte, c selection, offset time.Duration, res proxy.Result, err error) {
	if x.ev.Trace == nil {
		return
	}
	a := event.Attempt{Span: span, Provider: c.provider.Name, Model: c.model, Start: x.start.Add(offset),
		Duration: time.Since(x.start) - offset, Status: res.Status}
	switch {
	case errors.Is(err, proxy.ErrRetryable):
		a.Failure = strconv.Itoa(res.Status)
	case res.Status != 0:
	case x.r.Context().Err() != nil:
		a.Failure = "client closed"
	default:
		a.Failure = "unreachable"
	}
	x.ev.Ext().Attempts = append(x.ev.Ext().Attempts, a)
}
