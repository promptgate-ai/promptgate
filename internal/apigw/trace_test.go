// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// TestTraceContext: with telemetry on, an API call joins the caller's
// trace and the API gets PromptGate's span as its parent.
func TestTraceContext(t *testing.T) {
	const caller = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	h := newHarness(t, func(_ *harness, c *config.Config) { c.Telemetry.OTLP.Endpoint = "http://127.0.0.1:9" })
	if r := h.do("GET", "/api/echo/x", h.full, "", "traceparent", caller); r.status != 200 {
		t.Fatalf("status %d", r.status)
	}
	e := h.logged()[0]
	got := h.received()[0].header.Get("traceparent")
	if e.Trace == nil || got != "00-4bf92f3577b34da6a3ce929d0e0e4736-"+hex.EncodeToString(e.Trace.Span[:])+"-01" ||
		hex.EncodeToString(e.Trace.Parent[:]) != "00f067aa0ba902b7" {
		t.Errorf("event trace %+v, upstream traceparent %q", e.Trace, got)
	}

	// Off: no trace context, and PromptGate sets no traceparent of its own.
	off := newHarness(t)
	off.do("GET", "/api/echo/x", off.full, "", "traceparent", caller)
	if e := off.logged()[0]; e.Trace != nil || strings.Contains(off.received()[0].header.Get("traceparent"), "-01") &&
		off.received()[0].header.Get("traceparent") != caller {
		t.Errorf("telemetry off: %+v %q", e.Trace, off.received()[0].header.Get("traceparent"))
	}
}
