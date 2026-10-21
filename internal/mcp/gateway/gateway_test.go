// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// twoServers: docs is modern and hides delete_all, files is legacy.
func twoServers(t *testing.T) (*harness, *upstreamServer, *upstreamServer) {
	docs, files := newUpstream(t, false), newUpstream(t, true)
	h := newHarness(t, map[string]config.MCPServer{
		"docs":  {URL: docs.URL, Tools: config.MCPTools{Deny: []string{"delete_*"}}},
		"files": {URL: files.URL},
	})
	return h, docs, files
}

func TestAccess(t *testing.T) {
	h, _, _ := twoServers(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if a := h.post("", body, nil); a.status != 401 || a.header.Get("WWW-Authenticate") == "" || errCode(a) != mcp.CodeInvalidRequest {
		t.Errorf("no key: %d %s", a.status, a.body)
	}
	if a := h.post("pg_wrong", body, nil); a.status != 401 {
		t.Errorf("bad key: %d", a.status)
	}
	if a := h.post(h.full, body, http.Header{"Origin": {"https://evil.example"}}); a.status != 403 {
		t.Errorf("foreign origin: %d", a.status)
	}
	if a := h.post(h.full, body, http.Header{"Origin": {"http://localhost:6274"}}); a.status != 200 {
		t.Errorf("local origin: %d %s", a.status, a.body)
	}
	r, _ := http.NewRequest(http.MethodGet, h.url, nil)
	r.Header.Set("Authorization", "Bearer "+h.full)
	if resp, err := http.DefaultClient.Do(r); err != nil || resp.StatusCode != 405 || resp.Header.Get("Allow") != "POST, DELETE" {
		t.Errorf("GET: %v %v", resp, err)
	}
	if a := h.post(h.full, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil); a.status != 400 ||
		!strings.Contains(a.body, "initialize") {
		t.Errorf("legacy request without session: %d %s", a.status, a.body)
	}
	if a := h.post(h.full, `{"jsonrpc":"2.0","id":1`, nil); a.status != 400 || errCode(a) != mcp.CodeParseError {
		t.Errorf("parse error: %d %s", a.status, a.body)
	}
	if a := h.post(h.full, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); a.status != 202 {
		t.Errorf("notification: %d", a.status)
	}
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", int(config.DefaultMCPResultBytes)) + `"}}`
	if a := h.post(h.full, big, nil); a.status != 413 {
		t.Errorf("too large: %d", a.status)
	}
}

func TestLegacySession(t *testing.T) {
	h, docs, files := twoServers(t)
	sid := h.initialize(h.full, mcp.Version20250618)
	a := h.legacy(h.full, sid, "tools/list", "")
	got := names(t, a, "tools", "name")
	want := []string{"docs__search", "docs__hang", "files__search", "files__hang", "files__delete_all"}
	if !slices.Equal(got, want) {
		t.Errorf("tools = %v, want %v", got, want)
	}
	if strings.Contains(a.body, "resultType") {
		t.Errorf("legacy agent got a modern field: %s", a.body)
	}
	a = h.legacy(h.full, sid, "tools/call", `{"name":"files__search","arguments":{"q":"x"}}`)
	if a.msg == nil || a.msg.Kind() != mcp.KindResult || !strings.Contains(string(a.msg.Result), "called search") || string(a.msg.ID) != "7" {
		t.Errorf("call: %d %s", a.status, a.body)
	}
	if p := files.seen("tools/call"); !strings.Contains(p, `"name":"search"`) || strings.Contains(p, "io.modelcontextprotocol") {
		t.Errorf("legacy server got %s", p)
	}
	a = h.legacy(h.full, sid, "tools/call", `{"name":"docs__search"}`)
	if p := docs.seen("tools/call"); a.msg.Kind() != mcp.KindResult || !strings.Contains(p, mcp.MetaProtocolVersion) ||
		strings.Contains(p, `"name":"test"`) {
		t.Errorf("modern server got %s (agent identity must not leak)", p)
	}
	for _, name := range []string{"docs__delete_all", "nope__search", "search", "docs__"} {
		if a := h.legacy(h.full, sid, "tools/call", `{"name":"`+name+`"}`); errCode(a) != mcp.CodeInvalidParams ||
			!strings.Contains(a.body, "Unknown tool") {
			t.Errorf("%s: %s", name, a.body)
		}
	}
	if a := h.legacy(h.full, sid, "tools/list", `{"cursor":"abc"}`); errCode(a) != mcp.CodeInvalidParams {
		t.Errorf("foreign cursor: %s", a.body)
	}
	if a := h.legacy(h.full, sid, "initialize", `{"protocolVersion":"2025-06-18"}`); errCode(a) != mcp.CodeInvalidRequest {
		t.Errorf("second initialize: %s", a.body)
	}
	if a := h.legacy(h.full, sid, "completion/complete", `{}`); errCode(a) != mcp.CodeMethodNotFound || a.status != 200 {
		t.Errorf("unknown method: %d %s", a.status, a.body)
	}
	if a := h.legacy(h.other, sid, "ping", ""); a.status != 404 {
		t.Errorf("session of another key: %d", a.status)
	}
	if a := h.legacy(h.full, "nope", "ping", ""); a.status != 404 {
		t.Errorf("unknown session: %d", a.status)
	}
	if a := h.post(h.full, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, http.Header{mcp.HeaderSessionID: {sid},
		mcp.HeaderProtocolVersion: {"1999-01-01"}}); a.status != 400 {
		t.Errorf("bad version header: %d", a.status)
	}
	del := func(key string) int {
		r, _ := http.NewRequest(http.MethodDelete, h.url, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set(mcp.HeaderSessionID, sid)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if del(h.other) != 404 || del(h.full) != 204 || del(h.full) != 404 {
		t.Error("DELETE ends the session of its own key only")
	}
	if a := h.legacy(h.full, sid, "ping", ""); a.status != 404 {
		t.Errorf("ended session: %d", a.status)
	}
}

func TestInitializeVersions(t *testing.T) {
	h, _, _ := twoServers(t)
	for requested, want := range map[string]string{
		mcp.Version20250326: mcp.Version20250326,
		"2024-11-05":        mcp.LatestLegacy,
		mcp.LatestModern:    mcp.LatestLegacy,
	} {
		a := h.post(h.full, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"`+requested+
			`","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, nil)
		if !strings.Contains(a.body, `"protocolVersion":"`+want+`"`) || !strings.Contains(a.body, `"tools":{}`) {
			t.Errorf("%s: %s", requested, a.body)
		}
	}
	if a := h.post(h.full, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{}}`, nil); a.status != 400 {
		t.Errorf("initialize without version: %d", a.status)
	}
}

func TestModern(t *testing.T) {
	h, _, files := twoServers(t)
	a := h.modern(h.full, mcp.MethodDiscover, "")
	if a.status != 200 || !strings.Contains(a.body, `"supportedVersions":["2026-07-28"]`) || !strings.Contains(a.body, `"resultType":"complete"`) {
		t.Errorf("discover: %d %s", a.status, a.body)
	}
	a = h.modern(h.full, "tools/list", "")
	if len(names(t, a, "tools", "name")) != 5 || !strings.Contains(a.body, `"resultType":"complete"`) {
		t.Errorf("tools/list: %s", a.body)
	}
	a = h.modern(h.full, "tools/call", `{"name":"files__search"}`)
	if a.msg.Kind() != mcp.KindResult || !strings.Contains(string(a.msg.Result), `"resultType":"complete"`) {
		t.Errorf("call: %s", a.body)
	}
	if p := files.seen("tools/call"); strings.Contains(p, "io.modelcontextprotocol") {
		t.Errorf("modern agent's _meta reached a legacy server: %s", p)
	}
	if a := h.modern(h.full, "tools/call", `{"name":"nope__x"}`); a.status != 400 || errCode(a) != mcp.CodeInvalidParams {
		t.Errorf("modern error status: %d %s", a.status, a.body)
	}

	m := h.modernMessage("tools/list", "")
	b, _ := m.Encode()
	if a := h.post(h.full, string(b), nil); a.status != 400 || errCode(a) != mcp.CodeHeaderMismatch {
		t.Errorf("missing headers: %d %s", a.status, a.body)
	}
	hdr := http.Header{}
	mcp.SetHeaders(hdr, m, mcp.LatestModern)
	hdr.Set(mcp.HeaderMethod, "tools/call")
	if a := h.post(h.full, string(b), hdr); errCode(a) != mcp.CodeHeaderMismatch {
		t.Errorf("method mismatch: %s", a.body)
	}
	old := strings.Replace(string(b), mcp.LatestModern, "2099-01-01", 1)
	hdr.Set(mcp.HeaderMethod, "tools/list")
	hdr.Set(mcp.HeaderProtocolVersion, "2099-01-01")
	if a := h.post(h.full, old, hdr); a.status != 400 || errCode(a) != mcp.CodeUnsupportedProtocolVersion {
		t.Errorf("unsupported version: %d %s", a.status, a.body)
	}
	if a := h.post(h.full, `[`+string(b)+`]`, hdr); a.status != 400 {
		t.Errorf("modern batch: %d", a.status)
	}
}

func TestBatch(t *testing.T) {
	h, _, _ := twoServers(t)
	sid := h.initialize(h.full, mcp.Version20250326)
	a := h.post(h.full, `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},`+
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"docs__search"}}]`, http.Header{mcp.HeaderSessionID: {sid}})
	if a.status != 200 || !strings.HasPrefix(a.body, `[{"jsonrpc":"2.0","id":1,"result":{}}`) || !strings.Contains(a.body, `"id":2`) {
		t.Errorf("batch: %d %s", a.status, a.body)
	}
	sid = h.initialize(h.full, mcp.Version20250618)
	if a := h.post(h.full, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, http.Header{mcp.HeaderSessionID: {sid}}); a.status != 400 {
		t.Errorf("batch in 2025-06-18: %d %s", a.status, a.body)
	}
}
