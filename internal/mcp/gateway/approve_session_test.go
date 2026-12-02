// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// TestApprovalsInSessions plays a legacy client: it reads the call's
// SSE stream, answers PromptGate's elicitation/create with a POST in
// the session, and reads on to the call's response.
func TestApprovalsInSessions(t *testing.T) {
	docs := newUpstream(t, false)
	docs.tools = `{"name":"drop","inputSchema":{"type":"object"}}`
	var plain string
	h := newHarness(t, map[string]config.MCPServer{"docs": {URL: docs.URL}}, func(c *config.Config) {
		p, hash, _ := auth.Generate()
		plain = p
		c.Keys = append(c.Keys, config.Key{Name: "careful", Hash: hash, Approve: config.ClassWrite})
	})
	var trail []audit.Entry
	h.gw.opts.Audit = func(_ context.Context, e audit.Entry) error { trail = append(trail, e); return nil }
	open := func(version string) string {
		a := h.post(plain, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"`+version+
			`","capabilities":{"elicitation":{}},"clientInfo":{"name":"test","version":"1"}}}`, nil)
		return a.header.Get(mcp.HeaderSessionID)
	}
	called := func() string {
		docs.mu.Lock()
		defer docs.mu.Unlock()
		s := docs.last[mcp.MethodToolsCall]
		delete(docs.last, mcp.MethodToolsCall)
		return s
	}
	for _, tc := range []struct {
		version, action string
		mode            bool
	}{{mcp.Version20250618, "accept", false}, {mcp.Version20251125, "accept", true}, {mcp.Version20251125, "decline", true}} {
		sid := open(tc.version)
		req, _ := http.NewRequest("POST", h.url, strings.NewReader(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"docs__drop","arguments":{"id":1}}}`))
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set(mcp.HeaderSessionID, sid)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		events := sseMessages(t, bufio.NewReader(resp.Body))
		ask := <-events
		var p struct {
			Mode    string `json:"mode"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(ask.Params, &p)
		if ask.Method != "elicitation/create" || !strings.Contains(p.Message, "docs__drop (deletes)") || (p.Mode == "form") != tc.mode || called() != "" {
			t.Fatalf("%s: asked %+v %+v", tc.version, ask, p)
		}
		ans := h.post(plain, `{"jsonrpc":"2.0","id":`+string(ask.ID)+`,"result":{"action":"`+tc.action+`"}}`, http.Header{mcp.HeaderSessionID: {sid}})
		if ans.status != http.StatusAccepted {
			t.Errorf("answer: %d %s", ans.status, ans.body)
		}
		final := <-events
		resp.Body.Close()
		got := called()
		switch {
		case tc.action == "accept" && (final.Result == nil || strings.Contains(string(final.Result), `"isError":true`) || got == ""):
			t.Errorf("%s accept: %s, server saw %q", tc.version, final.Result, got)
		case tc.action != "accept" && (!strings.Contains(string(final.Result), "did not approve") || got != ""):
			t.Errorf("%s decline: %s, server saw %q", tc.version, final.Result, got)
		}
	}
	if len(trail) != 3 || trail[2].Action != "tool.declined" {
		t.Errorf("audit: %+v", trail)
	}
	// A client that takes no stream can't be asked.
	sid := open(mcp.Version20250618)
	a := h.post(plain, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"docs__drop"}}`,
		http.Header{mcp.HeaderSessionID: {sid}, "Accept": {"application/json"}})
	if errCode(a) != mcp.CodeMissingRequiredClientCapability || called() != "" {
		t.Errorf("no stream: %s", a.body)
	}
}

// sseMessages decodes the messages of an SSE stream as they arrive.
func sseMessages(t *testing.T, r *bufio.Reader) <-chan *mcp.Message {
	out := make(chan *mcp.Message, 4)
	go func() {
		defer close(out)
		var data strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "data: "):
				data.WriteString(strings.TrimPrefix(line, "data: "))
			case line == "" && data.Len() > 0:
				m, e := mcp.Decode([]byte(data.String()))
				if e != nil {
					t.Errorf("event: %v", e)
					return
				}
				out <- m
				data.Reset()
			}
		}
	}()
	return out
}
