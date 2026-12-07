// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/bench/mockmcp"
	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// benchGateway serves n mock servers through a gateway; requests go to
// its handler in process, the servers over loopback HTTP.
func benchGateway(b *testing.B, n int, guards ...config.GuardRules) (http.Handler, string) {
	up := httptest.NewServer(mockmcp.New(20))
	b.Cleanup(up.Close)
	cfg := config.Default()
	cfg.MCP.Servers = map[string]config.MCPServer{}
	for i := range n {
		cfg.MCP.Servers[fmt.Sprint("s", i)] = config.MCPServer{URL: fmt.Sprintf("%s/s%d", up.URL, i)}
	}
	if guards != nil {
		cfg.Guardrails = config.Guardrails{Rules: guards[0]}
	}
	plain, hash, _ := auth.Generate()
	cfg.Keys = []config.Key{{Name: "bench", Hash: hash}}
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		b.Fatal(err)
	}
	set := servers.New(nil, nil)
	set.Apply(cfg.MCP)
	b.Cleanup(set.Close)
	return New(Options{Snapshot: func() *snapshot.Snapshot { return snap }, Servers: set}), plain
}

func benchRequest(b *testing.B, h http.Handler, key, method, params string) {
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + params +
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
	m, _ := mcp.Decode([]byte(body))
	hdr := http.Header{"Authorization": {"Bearer " + key}, "Content-Type": {"application/json"}}
	mcp.SetHeaders(hdr, m, mcp.LatestModern)
	run := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		r.Header = hdr.Clone()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := run(); w.Code != 200 || strings.Contains(w.Body.String(), `"error"`) { // warm: connect, cache
		b.Fatalf("%d %s", w.Code, w.Body)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		run()
	}
}

// One tool call: the gateway's work plus one loopback round trip.
func BenchmarkToolsCall(b *testing.B) {
	h, key := benchGateway(b, 1)
	benchRequest(b, h, key, "tools/call", `"name":"s0__tool3","arguments":{"q":"x"},`)
}

// tools/list merged from 10 servers, all lists cached.
func BenchmarkToolsListCached10(b *testing.B) {
	h, key := benchGateway(b, 10)
	benchRequest(b, h, key, "tools/list", "")
}

// The same with tool pinning on: every listed tool checked against its pin.
func BenchmarkToolsListCached10Pinned(b *testing.B) {
	h, key := benchGateway(b, 10)
	st, err := store.OpenPins(filepath.Join(b.TempDir(), "log.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	h.(*Gateway).opts.Pins = st
	benchRequest(b, h, key, "tools/list", "")
}

// releaseGuards are the release bench's content guards.
var releaseGuards = config.GuardRules{"secrets": {"action": "block"}, "pii": {}, "prompt_injection": {"roles": []any{"user", "tool"}},
	"keywords": {"words": []any{"Project Falcon"}}, "token_saver": {}}

// The same with every content guard on both directions and on the
// tool definitions.
func BenchmarkToolsCallGuarded(b *testing.B) {
	h, key := benchGateway(b, 1, releaseGuards)
	benchRequest(b, h, key, "tools/call", `"name":"s0__tool3","arguments":{"q":"what is new"},`)
}

func BenchmarkToolsListCached10Guarded(b *testing.B) {
	h, key := benchGateway(b, 10, releaseGuards)
	benchRequest(b, h, key, "tools/list", "")
}
