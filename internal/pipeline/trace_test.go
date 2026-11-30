// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

const callerTrace = "4bf92f3577b34da6a3ce929d0e0e4736"

func (c *chain) askTraced(model, traceparent string) {
	c.t.Helper()
	req, _ := http.NewRequest("POST", c.gw.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+c.key)
	if traceparent != "" {
		req.Header.Set("traceparent", traceparent)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
}

// TestTraceContext: with telemetry on, a request joins the caller's
// trace, every provider call gets its own span id as traceparent, and
// the event lists the attempts — the replaced one with why.
func TestTraceContext(t *testing.T) {
	c := newChain(t, func(cfg *config.Config) { cfg.Telemetry.OTLP.Endpoint = "http://127.0.0.1:9" })
	c.set(map[string]int{"anthropic": 529})
	c.askTraced("smart", "00-"+callerTrace+"-00f067aa0ba902b7-01")
	c.mu.Lock()
	e := c.events[len(c.events)-1]
	first, second := c.got["anthropic#traceparent"], c.got["openai#traceparent"]
	c.mu.Unlock()
	if e.Trace == nil || hex.EncodeToString(e.Trace.Trace[:]) != callerTrace || hex.EncodeToString(e.Trace.Parent[:]) != "00f067aa0ba902b7" ||
		!e.Trace.Sampled || len(e.Extras().Attempts) != 2 {
		t.Fatalf("trace %+v, attempts %+v", e.Trace, e.Extras().Attempts)
	}
	attempts := e.Extras().Attempts
	a, b := attempts[0], attempts[1]
	if a.Provider != "anthropic" || a.Failure != "529" || a.Status != 529 || b.Provider != "openai" || b.Failure != "" || b.Status != 200 {
		t.Errorf("attempts %+v", attempts)
	}
	for i, got := range []string{first, second} {
		want := "00-" + callerTrace + "-" + hex.EncodeToString(attempts[i].Span[:]) + "-01"
		if got != want || attempts[i].Span == e.Trace.Span {
			t.Errorf("attempt %d sent traceparent %q, want %q", i, got, want)
		}
	}

	// Without telemetry the client's traceparent passes through as is.
	off := newChain(t, nil)
	off.askTraced("smart", "00-"+callerTrace+"-00f067aa0ba902b7-01")
	off.mu.Lock()
	defer off.mu.Unlock()
	if ev := off.events[len(off.events)-1]; ev.Trace != nil || ev.Extras().Attempts != nil ||
		off.got["anthropic#traceparent"] != "00-"+callerTrace+"-00f067aa0ba902b7-01" {
		t.Errorf("telemetry off: %+v %q", ev.Trace, off.got["anthropic#traceparent"])
	}
}
