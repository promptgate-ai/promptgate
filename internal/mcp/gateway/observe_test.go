// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

func TestRequestLog(t *testing.T) {
	docs := newUpstream(t, false)
	docs.tools = `{"name":"search","inputSchema":{"type":"object"}},{"name":"broken","inputSchema":{"type":"object"}}`
	h := newHarness(t, map[string]config.MCPServer{
		"docs": {URL: docs.URL},
		"gone": {URL: "http://127.0.0.1:1/mcp", Timeout: config.Duration(2 * time.Second)},
	})
	sid := h.initialize(h.full, mcp.Version20250618)
	h.legacy(h.full, sid, "ping", "")
	h.legacy(h.full, sid, "tools/list", "")
	h.legacy(h.full, sid, "tools/call", `{"name":"docs__search"}`)
	h.legacy(h.full, sid, "tools/call", `{"name":"docs__fails"}`)
	h.legacy(h.full, sid, "tools/call", `{"name":"nope__x"}`)
	h.legacy(h.full, sid, "tools/call", `{"name":"gone__x"}`)
	h.legacy(h.full, sid, "prompts/get", `{"name":"docs__summary"}`)
	h.legacy(h.full, sid, "resources/read", `{"uri":"docs://readme"}`)
	h.legacy(h.full, sid, "completion/complete", `{}`)
	got := h.logged()
	want := []struct {
		route, server, name string
		status              int
	}{
		{"tools/list", "", "tools/list", 200},
		{"tools/call", "docs", "search", 200},
		{"tools/call", "docs", "fails", 200},
		{"tools/call", "", "nope__x", 400},
		{"tools/call", "gone", "x", 502},
		{"prompts/get", "docs", "summary", 200},
		{"resources/read", "docs", "docs://readme", 200},
		{"completion/complete", "", "completion/complete", 404},
	}
	if len(got) != len(want) {
		t.Fatalf("%d events, want %d (pings are not logged): %+v", len(got), len(want), got)
	}
	for i, w := range want {
		e := got[i]
		if e.Route != w.route || e.Provider != w.server || e.Model != w.name || e.Status != w.status ||
			e.Surface != event.SurfaceMCP || e.Key != "full" || e.Duration < 0 { // Windows clocks may round a fast call to 0
			t.Errorf("event %d = %+v, want %+v", i, e, w)
		}
	}
	if got[1].Bytes == 0 || got[1].Err != nil || got[2].Err != errToolFailed || got[4].Err == nil ||
		!strings.Contains(got[4].Err.Error(), "MCP server gone") {
		t.Errorf("bytes/errors: %+v / %+v / %+v", got[1], got[2], got[4])
	}
}

func TestRateLimits(t *testing.T) {
	docs := newUpstream(t, false)
	h := newHarness(t, map[string]config.MCPServer{"docs": {URL: docs.URL}, "other": {URL: docs.URL}}, func(c *config.Config) {
		c.Limits.MCP = map[string]config.Limit{
			"docs/search": {Requests: config.Rate{N: 1, Per: time.Hour}},
			"*":           {Requests: config.Rate{N: 2, Per: time.Hour}},
		}
	})
	sid := h.initialize(h.full, mcp.Version20250618)
	call := func(name string) answer {
		return h.legacy(h.full, sid, "tools/call", `{"name":"`+name+`"}`)
	}
	if a := call("docs__search"); a.msg.Kind() != mcp.KindResult {
		t.Fatalf("first: %s", a.body)
	}
	a := call("docs__search")
	if errCode(a) != codeRateLimited || !strings.Contains(a.body, "tool docs/search (1/h)") || !strings.Contains(a.body, `"retryAfter"`) {
		t.Errorf("tool limit: %s", a.body)
	}
	// The refused call gave the server's token back: one more call fits.
	if a := call("docs__hang_not"); a.msg.Kind() != mcp.KindResult {
		t.Errorf("server token refunded: %s", a.body)
	}
	if a := call("docs__other"); !strings.Contains(a.body, "server docs (2/h)") {
		t.Errorf("server limit: %s", a.body)
	}
	if a := call("other__x"); a.msg.Kind() != mcp.KindResult {
		t.Errorf(`"*" counts per server: %s`, a.body)
	}
	if a := h.legacy(h.full, sid, "tools/list", ""); a.msg.Kind() != mcp.KindResult {
		t.Errorf("lists are not limited: %s", a.body)
	}
	ev := h.logged()
	if ev[1].Status != 429 || ev[1].Provider != "docs" || ev[1].Model != "search" {
		t.Errorf("limited call logged as %+v", ev[1])
	}
}
