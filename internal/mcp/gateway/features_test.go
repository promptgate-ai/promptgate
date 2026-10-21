// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

func TestKeyAllowlist(t *testing.T) {
	h, _, _ := twoServers(t)
	sid := h.initialize(h.narrow, mcp.Version20250618)
	if got := names(t, h.legacy(h.narrow, sid, "tools/list", ""), "tools", "name"); !slices.Equal(got, []string{"docs__search"}) {
		t.Errorf("narrow tools = %v", got)
	}
	if a := h.legacy(h.narrow, sid, "tools/call", `{"name":"docs__hang"}`); !strings.Contains(a.body, "Unknown tool: docs__hang") {
		t.Errorf("tool outside the key: %s", a.body)
	}
	if a := h.legacy(h.narrow, sid, "tools/call", `{"name":"docs__search"}`); a.msg.Kind() != mcp.KindResult {
		t.Errorf("allowed tool: %s", a.body)
	}
	// One tool of a server doesn't open its prompts and resources.
	if got := names(t, h.legacy(h.narrow, sid, "prompts/list", ""), "prompts", "name"); len(got) != 0 {
		t.Errorf("narrow prompts = %v", got)
	}
	if a := h.legacy(h.narrow, sid, "prompts/get", `{"name":"docs__summary"}`); errCode(a) != mcp.CodeInvalidParams {
		t.Errorf("prompt outside the key: %s", a.body)
	}
	if a := h.legacy(h.narrow, sid, "resources/read", `{"uri":"docs://readme"}`); errCode(a) != mcp.CodeResourceNotFound {
		t.Errorf("resource outside the key: %s", a.body)
	}
}

func TestPromptsAndResources(t *testing.T) {
	h, docs, _ := twoServers(t)
	sid := h.initialize(h.full, mcp.Version20250618)
	if got := names(t, h.legacy(h.full, sid, "prompts/list", ""), "prompts", "name"); !slices.Equal(got, []string{"docs__summary", "files__summary"}) {
		t.Errorf("prompts = %v", got)
	}
	if a := h.legacy(h.full, sid, "prompts/get", `{"name":"docs__summary","arguments":{"a":"b"}}`); a.msg.Kind() != mcp.KindResult ||
		!strings.Contains(docs.seen("prompts/get"), `"name":"summary"`) {
		t.Errorf("prompts/get: %s / %s", a.body, docs.seen("prompts/get"))
	}
	if got := names(t, h.legacy(h.full, sid, "resources/list", ""), "resources", "uri"); !slices.Equal(got, []string{"docs://readme", "docs://readme"}) {
		t.Errorf("resources = %v", got)
	}
	if got := names(t, h.legacy(h.full, sid, "resources/templates/list", ""), "resourceTemplates", "uriTemplate"); len(got) != 2 {
		t.Errorf("templates = %v", got)
	}
	for _, uri := range []string{"docs://readme", "docs://pages/42"} {
		if a := h.legacy(h.full, sid, "resources/read", `{"uri":"`+uri+`"}`); a.msg.Kind() != mcp.KindResult {
			t.Errorf("read %s: %s", uri, a.body)
		}
	}
	if a := h.legacy(h.full, sid, "resources/read", `{"uri":"other://x"}`); errCode(a) != mcp.CodeResourceNotFound {
		t.Errorf("unknown resource: %s", a.body)
	}
	if a := h.legacy(h.full, sid, "resources/read", `{}`); errCode(a) != mcp.CodeInvalidParams {
		t.Errorf("no uri: %s", a.body)
	}
}

func TestFailingServerLeftOut(t *testing.T) {
	docs := newUpstream(t, false)
	h := newHarness(t, map[string]config.MCPServer{
		"docs": {URL: docs.URL},
		"gone": {URL: "http://127.0.0.1:1/mcp", Timeout: config.Duration(2 * time.Second)},
	})
	a := h.modern(h.full, "tools/list", "")
	if got := names(t, a, "tools", "name"); len(got) != 3 || !strings.Contains(a.body, `"dev.promptgate/unavailable":["gone"]`) {
		t.Errorf("tools = %v, body %s", got, a.body)
	}
	a = h.modern(h.full, "tools/call", `{"name":"gone__x"}`)
	if errCode(a) != mcp.CodeInternalError || !strings.Contains(a.body, "MCP server gone") {
		t.Errorf("call to a dead server: %s", a.body)
	}
}

func TestListCache(t *testing.T) {
	h, docs, _ := twoServers(t)
	for range 3 {
		h.modern(h.full, "tools/list", "")
	}
	docs.mu.Lock()
	n := docs.lists
	docs.mu.Unlock()
	if n != 1 {
		t.Errorf("tools/list reached the server %d times, want 1", n)
	}
	// A server's own shorter ttlMs wins.
	short := newUpstream(t, false)
	short.extra = `,"ttlMs":1000`
	h = newHarness(t, map[string]config.MCPServer{"s": {URL: short.URL}})
	now := time.Now()
	h.gw.lists.now = func() time.Time { return now }
	h.modern(h.full, "tools/list", "")
	h.modern(h.full, "tools/list", "")
	now = now.Add(2 * time.Second)
	h.modern(h.full, "tools/list", "")
	short.mu.Lock()
	defer short.mu.Unlock()
	if short.lists != 2 {
		t.Errorf("tools/list reached the server %d times, want 2", short.lists)
	}
}

func TestProgressStream(t *testing.T) {
	h, _, _ := twoServers(t)
	sid := h.initialize(h.full, mcp.Version20250618)
	a := h.legacy(h.full, sid, "tools/call", `{"name":"docs__search","_meta":{"progressToken":"tok-1"}}`)
	if a.header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("not a stream: %s %s", a.header.Get("Content-Type"), a.body)
	}
	progress := strings.Index(a.body, `"method":"notifications/progress"`)
	done := strings.Index(a.body, `"text":"done"`)
	if progress < 0 || done < progress || !strings.Contains(a.body, `"progressToken":"tok-1"`) || !strings.Contains(a.body, `"id":7`) {
		t.Errorf("stream:\n%s", a.body)
	}
	// Without SSE in Accept the agent gets JSON and no progress.
	a = h.post(h.full, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"docs__search","_meta":{"progressToken":1}}}`,
		http.Header{mcp.HeaderSessionID: {sid}, "Accept": {"application/json"}})
	if !strings.HasPrefix(a.header.Get("Content-Type"), "application/json") || !strings.Contains(a.body, "done") {
		t.Errorf("json answer: %s", a.body)
	}
}

func TestCancel(t *testing.T) {
	h, docs, _ := twoServers(t)
	sid := h.initialize(h.full, mcp.Version20250618)
	got := make(chan answer, 1)
	go func() { got <- h.legacy(h.full, sid, "tools/call", `{"name":"docs__hang"}`) }()
	deadline := time.Now().Add(5 * time.Second)
	for docs.seen("tools/call") == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if a := h.post(h.full, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`,
		http.Header{mcp.HeaderSessionID: {sid}}); a.status != 202 {
		t.Fatalf("cancel: %d", a.status)
	}
	select {
	case a := <-got:
		if !strings.Contains(a.body, "cancelled") {
			t.Errorf("cancelled call: %s", a.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call was not cancelled")
	}
}

func TestParamHeaders(t *testing.T) {
	up := newUpstream(t, false)
	up.tools = `{"name":"geo","inputSchema":{"type":"object","properties":{"region":{"type":"string","x-mcp-header":"Region"}}}},` +
		`{"name":"broken","inputSchema":{"type":"object","properties":{"o":{"type":"object","x-mcp-header":"O"}}}}`
	h := newHarness(t, map[string]config.MCPServer{"geo": {URL: up.URL}})
	if got := names(t, h.modern(h.full, "tools/list", ""), "tools", "name"); !slices.Equal(got, []string{"geo__geo"}) {
		t.Errorf("tools = %v (broken annotations must be left out)", got)
	}
	h.modern(h.full, "tools/call", `{"name":"geo__geo","arguments":{"region":"eu-west"}}`)
	up.mu.Lock()
	region := up.headers.Get("Mcp-Param-Region")
	up.mu.Unlock()
	if region != "eu-west" {
		t.Errorf("Mcp-Param-Region = %q", region)
	}
	if a := h.modern(h.full, "tools/call", `{"name":"geo__broken"}`); errCode(a) != mcp.CodeInvalidParams {
		t.Errorf("broken tool: %s", a.body)
	}
}

func TestDo(t *testing.T) {
	h, _, _ := twoServers(t)
	m, _ := mcp.NewRequest(mcp.IntID(1), mcp.MethodToolsCall, map[string]string{"name": "docs__search"})
	if resp := h.gw.Do(context.Background(), nil, m, nil); resp.Kind() != mcp.KindResult {
		t.Errorf("Do: %+v", resp.Error)
	}
}

func TestSessions(t *testing.T) {
	ss := newSessions()
	now := time.Now()
	ss.now = func() time.Time { return now }
	s := ss.create("k", mcp.Version20250618, mcp.Implementation{})
	if ss.get(s.id, "other") != nil || ss.get(s.id, "k") != s {
		t.Error("sessions are bound to their key")
	}
	cancelled := false
	s.track("1", func() { cancelled = true })
	now = now.Add(sessionIdle + time.Second)
	if ss.get(s.id, "k") != nil || !cancelled || ss.len() != 0 {
		t.Error("an idle session expires and cancels its requests")
	}
	for range maxSessions + 5 {
		ss.create("k", mcp.Version20250618, mcp.Implementation{})
	}
	if ss.len() != maxSessions {
		t.Errorf("sessions = %d, want %d", ss.len(), maxSessions)
	}
}
