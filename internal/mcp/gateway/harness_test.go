// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// harness runs a gateway in front of fake servers. full may use
// everything; narrow only docs/search.
type harness struct {
	t      *testing.T
	url    string
	gw     *Gateway
	full   string
	other  string // a second full-access key
	narrow string

	mu     sync.Mutex
	events []event.Event
}

// logged returns the events observed so far.
func (h *harness) logged() []event.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.events)
}

func newHarness(t *testing.T, srvs map[string]config.MCPServer, mutate ...func(*config.Config)) *harness {
	t.Helper()
	cfg := config.Default()
	cfg.MCP.Servers = srvs
	for _, m := range mutate {
		m(cfg)
	}
	h := &harness{t: t}
	var keys []config.Key
	for _, k := range []struct {
		name string
		mcp  []string
		dst  *string
	}{{"full", nil, &h.full}, {"other", nil, &h.other}, {"narrow", []string{"docs/search"}, &h.narrow}} {
		plain, hash, err := auth.Generate()
		if err != nil {
			t.Fatal(err)
		}
		*k.dst = plain
		keys = append(keys, config.Key{Name: k.name, Hash: hash, MCP: k.mcp})
	}
	cfg.Keys = append(keys, cfg.Keys...) // keys a mutate added too
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	set := servers.New(nil, nil)
	set.Apply(cfg.MCP)
	t.Cleanup(set.Close)
	h.gw = New(Options{Snapshot: func() *snapshot.Snapshot { return snap }, Servers: set, Observe: func(e event.Event) {
		h.mu.Lock()
		h.events = append(h.events, e)
		h.mu.Unlock()
	}})
	srv := httptest.NewServer(h.gw)
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

type answer struct {
	status int
	header http.Header
	body   string
	msg    *mcp.Message
}

// post sends body with key and extra headers.
func (h *harness) post(key, body string, hdr http.Header) answer {
	h.t.Helper()
	r, _ := http.NewRequest(http.MethodPost, h.url, strings.NewReader(body))
	for k, v := range hdr {
		r.Header[k] = v
	}
	r.Header.Set("Content-Type", "application/json")
	if r.Header.Get("Accept") == "" {
		r.Header.Set("Accept", "application/json, text/event-stream")
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	a := answer{status: resp.StatusCode, header: resp.Header, body: string(b)}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") && len(b) > 0 && b[0] == '{' {
		a.msg, _ = mcp.Decode(b)
	}
	return a
}

// initialize opens a legacy session and returns its id.
func (h *harness) initialize(key, version string) string {
	h.t.Helper()
	a := h.post(key, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"`+version+
		`","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`, nil)
	id := a.header.Get(mcp.HeaderSessionID)
	if a.status != 200 || id == "" {
		h.t.Fatalf("initialize: %d %s", a.status, a.body)
	}
	return id
}

// legacy sends a request in a session.
func (h *harness) legacy(key, sid, method, params string) answer {
	h.t.Helper()
	body := `{"jsonrpc":"2.0","id":7,"method":"` + method + `"`
	if params != "" {
		body += `,"params":` + params
	}
	return h.post(key, body+"}", http.Header{mcp.HeaderSessionID: {sid}})
}

// modern sends a 2026-07-28 request with matching headers.
func (h *harness) modern(key, method, params string) answer {
	h.t.Helper()
	m := h.modernMessage(method, params)
	hdr := http.Header{}
	mcp.SetHeaders(hdr, m, mcp.LatestModern)
	b, _ := m.Encode()
	return h.post(key, string(b), hdr)
}

func (h *harness) modernMessage(method, params string) *mcp.Message {
	if params == "" {
		params = "{}"
	}
	p, e := mcp.EditMeta(jsontext.Value(params), mcp.ModernMeta(mcp.LatestModern, mcp.Implementation{Name: "test", Version: "1"}, nil))
	if e != nil {
		h.t.Fatal(e)
	}
	m, _ := mcp.NewRequest(mcp.IntID(9), method, p)
	return m
}

// names reads the "name" (or uri) of every item of a list result.
func names(t *testing.T, a answer, field, key string) []string {
	t.Helper()
	if a.msg == nil || a.msg.Kind() != mcp.KindResult {
		t.Fatalf("not a result: %d %s", a.status, a.body)
	}
	var res map[string]jsontext.Value
	var items []map[string]any
	if json.Unmarshal(a.msg.Result, &res) != nil || json.Unmarshal(res[field], &items) != nil {
		t.Fatalf("list result: %s", a.msg.Result)
	}
	var out []string
	for _, it := range items {
		out = append(out, fmt.Sprint(it[key]))
	}
	return out
}

func errCode(a answer) int64 {
	if a.msg == nil || a.msg.Error == nil {
		return 0
	}
	return a.msg.Error.Code
}
