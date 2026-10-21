// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// fakeBridge answers endpoint calls like the AI Gateway would.
type fakeBridge struct {
	mu    sync.Mutex
	calls []BridgeCall
}

func (b *fakeBridge) Endpoint(_ context.Context, c BridgeCall) (int, []byte, error) {
	b.mu.Lock()
	b.calls = append(b.calls, c)
	b.mu.Unlock()
	switch c.Slug {
	case "refused":
		return 400, []byte(`{"error":{"message":"invalid variables: body is required"}}`), nil
	case "facts":
		return 200, []byte(`{"choices":[{"message":{"role":"assistant","content":"{\"answer\":\"42\"}"}}]}`), nil
	}
	content, _ := json.Marshal("summary of " + string(c.Body))
	return 200, []byte(`{"choices":[{"message":{"role":"assistant","content":` + string(content) + `}}]}`), nil
}

func endpointHarness(t *testing.T, mutate func(*config.Config)) (*harness, *fakeBridge) {
	h := newHarness(t, nil, func(c *config.Config) {
		c.Endpoints = map[string]config.Endpoint{
			"ticket":  {Model: "openai:gpt-4.1", Template: "{{ body }}", Variables: map[string]config.Variable{"body": {Type: config.VarText}}},
			"chat":    {Model: "openai:gpt-4.1", Description: "Free chat."},
			"facts":   {Model: "openai:gpt-4.1", Template: "{{ q }}", Variables: map[string]config.Variable{"q": {}}, OutputSchema: map[string]any{"type": "object"}},
			"refused": {Model: "openai:gpt-4.1", Template: "{{ body }}", Variables: map[string]config.Variable{"body": {}}},
			"hidden":  {Model: "openai:gpt-4.1", MCP: new(false)},
		}
		if mutate != nil {
			mutate(c)
		}
	})
	b := &fakeBridge{}
	h.gw.opts.Bridge = b
	return h, b
}

func TestEndpointTools(t *testing.T) {
	h, b := endpointHarness(t, nil)
	a := h.modern(h.full, "tools/list", "")
	got := names(t, a, "tools", "name")
	if !slices.Equal(got, []string{"endpoint__chat", "endpoint__facts", "endpoint__refused", "endpoint__ticket"}) {
		t.Errorf("tools = %v", got)
	}
	if !strings.Contains(a.body, `"description":"Free chat."`) || !strings.Contains(a.body, `"outputSchema":{"type":"object"}`) ||
		!strings.Contains(a.body, `"required":["input"]`) {
		t.Errorf("definitions: %s", a.body)
	}
	a = h.modern(h.full, "tools/call", `{"name":"endpoint__ticket","arguments":{"body":"printer on fire"}}`)
	if a.msg.Kind() != mcp.KindResult || !strings.Contains(a.body, `summary of {\"stream\":false,\"variables\":{\"body\":\"printer on fire\"}}`) {
		t.Errorf("call: %s", a.body)
	}
	if c := b.calls[0]; c.Credential != h.full || c.Slug != "ticket" || c.RemoteAddr == "" {
		t.Errorf("the endpoint is called as the agent: %+v", c)
	}
	a = h.modern(h.full, "tools/call", `{"name":"endpoint__facts","arguments":{"q":"?"}}`)
	if !strings.Contains(a.body, `"structuredContent":{"answer":"42"}`) {
		t.Errorf("structured: %s", a.body)
	}
	a = h.modern(h.full, "tools/call", `{"name":"endpoint__refused","arguments":{}}`)
	if !strings.Contains(a.body, `"isError":true`) || !strings.Contains(a.body, "body is required") {
		t.Errorf("refused: %s", a.body)
	}
	for _, name := range []string{"endpoint__hidden", "endpoint__ghost"} {
		if a := h.modern(h.full, "tools/call", `{"name":"`+name+`"}`); errCode(a) != mcp.CodeInvalidParams {
			t.Errorf("%s: %s", name, a.body)
		}
	}
	ev := h.logged()
	if e := ev[1]; e.Provider != "endpoint" || e.Model != "ticket" || e.Status != 200 {
		t.Errorf("logged %+v", e)
	}
	if e := ev[3]; e.Status != 400 || e.Err == nil || !strings.Contains(e.Err.Error(), "body is required") {
		t.Errorf("refusal logged %+v", e)
	}
	// The narrow key may use docs/search only.
	if got := names(t, h.modern(h.narrow, "tools/list", ""), "tools", "name"); len(got) != 0 {
		t.Errorf("narrow key sees %v", got)
	}
}

func TestEndpointToolsAccess(t *testing.T) {
	h, _ := endpointHarness(t, nil)
	rq := &req{snap: h.gw.opts.Snapshot(), key: &auth.Key{Endpoints: []string{"chat"}, MCP: []string{"endpoint/chat", "endpoint/ticket"}}}
	var tools []string
	for _, raw := range h.gw.endpointTools(rq) {
		var d struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &d)
		tools = append(tools, d.Name)
	}
	if !slices.Equal(tools, []string{"endpoint__chat"}) {
		t.Errorf("both the key's endpoints and its mcp list decide: %v", tools)
	}
	off, _ := endpointHarness(t, func(c *config.Config) { c.MCP.Endpoints = new(false) })
	if got := names(t, off.modern(off.full, "tools/list", ""), "tools", "name"); len(got) != 0 {
		t.Errorf("mcp.endpoints: false: %v", got)
	}
}

func TestHandlerBridge(t *testing.T) {
	var seen *http.Request
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		w.WriteHeader(201)
		w.WriteHeader(500) // ignored, like net/http
		_, _ = w.Write([]byte("ok"))
	})
	status, body, err := HandlerBridge(h, "/gw").Endpoint(context.Background(), BridgeCall{Slug: "faq", Body: []byte(`{}`),
		Credential: "pg_x", RemoteAddr: "10.0.0.1:5", Forwarded: "1.2.3.4"})
	if err != nil || status != 201 || string(body) != "ok" || seen.URL.Path != "/gw/faq" || seen.Header.Get("Authorization") != "Bearer pg_x" ||
		seen.RemoteAddr != "10.0.0.1:5" || seen.Header.Get("X-Forwarded-For") != "1.2.3.4" {
		t.Errorf("%d %s %v %+v", status, body, err, seen)
	}
}
