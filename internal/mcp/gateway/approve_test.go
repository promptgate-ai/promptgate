// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// ask sends a modern tools/call whose client declares caps.
func (h *harness) ask(key, params, caps string) answer {
	h.t.Helper()
	p, e := mcp.EditMeta(jsontext.Value(params), mcp.ModernMeta(mcp.LatestModern, mcp.Implementation{Name: "test", Version: "1"}, jsontext.Value(caps)))
	if e != nil {
		h.t.Fatal(e)
	}
	m, _ := mcp.NewRequest(mcp.IntID(9), mcp.MethodToolsCall, p)
	hdr := http.Header{}
	mcp.SetHeaders(hdr, m, mcp.LatestModern)
	b, _ := m.Encode()
	return h.post(key, string(b), hdr)
}

func TestApprovals(t *testing.T) {
	docs := newUpstream(t, false)
	docs.tools = `{"name":"search","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},` +
		`{"name":"drop","inputSchema":{"type":"object"}}`
	var plain string
	h := newHarness(t, map[string]config.MCPServer{"docs": {URL: docs.URL}}, func(c *config.Config) {
		p, hash, _ := auth.Generate()
		plain = p
		c.Keys = append(c.Keys, config.Key{Name: "careful", Hash: hash, Approve: config.ClassDelete})
	})
	var trail []audit.Entry
	h.gw.opts.Audit = func(_ context.Context, e audit.Entry) error { trail = append(trail, e); return nil }
	const elicits = `{"elicitation":{}}`
	called := func() string {
		docs.mu.Lock()
		defer docs.mu.Unlock()
		s := docs.last[mcp.MethodToolsCall]
		delete(docs.last, mcp.MethodToolsCall)
		return s
	}
	result := func(a answer) map[string]jsontext.Value {
		t.Helper()
		var r map[string]jsontext.Value
		if a.msg == nil || a.msg.Kind() != mcp.KindResult || json.Unmarshal(a.msg.Result, &r) != nil {
			t.Fatalf("not a result: %s", a.body)
		}
		return r
	}
	if a := h.ask(plain, `{"name":"docs__search","arguments":{"q":"x"}}`, elicits); result(a)["resultType"] != nil && string(result(a)["resultType"]) != `"complete"` || called() == "" {
		t.Errorf("a read passes: %s", a.body)
	}
	// A client that can't ask: refused, the server never sees it.
	if a := h.ask(plain, `{"name":"docs__drop","arguments":{"id":1}}`, `{}`); errCode(a) != mcp.CodeMissingRequiredClientCapability || called() != "" ||
		!strings.Contains(a.body, "requiredCapabilities") {
		t.Errorf("no elicitation: %s", a.body)
	}
	// The question.
	r := result(h.ask(plain, `{"name":"docs__drop","arguments":{"id":1}}`, elicits))
	var q struct {
		Requests map[string]struct {
			Method string `json:"method"`
			Params struct {
				Mode    string `json:"mode"`
				Message string `json:"message"`
			} `json:"params"`
		} `json:"inputRequests"`
	}
	_ = json.Unmarshal(mustMarshal(r), &q)
	ask := q.Requests[approvalInput]
	var state string
	_ = json.Unmarshal(r["requestState"], &state)
	if string(r["resultType"]) != `"input_required"` || ask.Method != "elicitation/create" || ask.Params.Mode != "form" ||
		!strings.Contains(ask.Params.Message, `docs__drop (deletes) for key "careful"`) || state == "" || called() != "" {
		t.Fatalf("question: %v", r)
	}
	retry := func(args, action, st string) answer {
		return h.ask(plain, `{"name":"docs__drop","arguments":`+args+`,"inputResponses":{"`+approvalInput+`":{"action":"`+action+`"}},"requestState":"`+st+`"}`, elicits)
	}
	// Other arguments or a changed state: asked again.
	for _, a := range []answer{retry(`{"id":2}`, "accept", state), retry(`{"id":1}`, "accept", state[:len(state)-2]+"AA")} {
		if string(result(a)["resultType"]) != `"input_required"` || called() != "" {
			t.Errorf("not the approved call: %s", a.body)
		}
	}
	// Each question once: the first try above used the state up.
	r = result(h.ask(plain, `{"name":"docs__drop","arguments":{"id":1}}`, elicits))
	_ = json.Unmarshal(r["requestState"], &state)
	if a := retry(`{ "id" : 1 }`, "accept", state); string(result(a)["isError"]) == "true" {
		t.Errorf("approved: %s", a.body)
	}
	if got := called(); got == "" || strings.Contains(got, "requestState") || strings.Contains(got, "inputResponses") || !strings.Contains(got, `"id"`) {
		t.Errorf("the server got %s", got)
	}
	if a := retry(`{"id":1}`, "accept", state); string(result(a)["resultType"]) != `"input_required"` || called() != "" {
		t.Errorf("replayed: %s", a.body)
	}
	r = result(h.ask(plain, `{"name":"docs__drop","arguments":{"id":1}}`, elicits))
	_ = json.Unmarshal(r["requestState"], &state)
	if a := retry(`{"id":1}`, "decline", state); string(result(a)["isError"]) != "true" || !strings.Contains(a.body, "did not approve") || called() != "" {
		t.Errorf("declined: %s", a.body)
	}
	if len(trail) != 2 || trail[0].Action != "tool.approved" || trail[1].Action != "tool.declined" || trail[0].Actor != "mcp:careful" ||
		!strings.Contains(trail[0].Detail, "docs__drop (delete)") {
		t.Errorf("audit: %+v", trail)
	}
	// A legacy session whose client declared no elicitation can't be asked.
	sid := h.initialize(plain, mcp.Version20250618)
	if a := h.legacy(plain, sid, "tools/call", `{"name":"docs__drop"}`); errCode(a) != mcp.CodeMissingRequiredClientCapability || called() != "" {
		t.Errorf("legacy: %s", a.body)
	}
}

func mustMarshal(v any) []byte { b, _ := json.Marshal(v); return b }

// The server's own round trips after a yes keep the approval: its state
// rides inside PromptGate's.
func TestApprovalWrapsServerState(t *testing.T) {
	g := New(Options{})
	st := &approvalState{Key: "k", Tool: "docs__drop", Args: argsDigest(nil)}
	resp, _ := mcp.NewResult(nil, map[string]any{"resultType": "input_required", "requestState": "server-1",
		"inputRequests": map[string]any{"login": map[string]any{"method": "elicitation/create"}}})
	resp = g.wrap(st, resp)
	var r struct {
		RequestState string `json:"requestState"`
	}
	_ = json.Unmarshal(resp.Result, &r)
	rq := &req{key: &auth.Key{Name: "k", Approve: config.ClassDelete}, era: mcp.EraModern}
	params := jsontext.Value(`{"name":"drop","requestState":"` + r.RequestState + `","inputResponses":{"login":{"action":"accept"}}}`)
	got, rej := g.approve(context.Background(), rq, &call{}, "docs__drop", config.ClassDelete, &params)
	if rej != nil || got == nil || !strings.Contains(string(params), `"requestState":"server-1"`) || !strings.Contains(string(params), `"login"`) {
		t.Errorf("unwrapped: %s %v", params, rej)
	}
	// A server that asks without a state of its own: none goes back.
	resp, _ = mcp.NewResult(nil, map[string]any{"resultType": "input_required", "inputRequests": map[string]any{}})
	_ = json.Unmarshal(g.wrap(st, resp).Result, &r)
	params = jsontext.Value(`{"name":"drop","requestState":"` + r.RequestState + `"}`)
	if got, rej := g.approve(context.Background(), rq, &call{}, "docs__drop", config.ClassDelete, &params); rej != nil || got == nil || strings.Contains(string(params), "requestState") {
		t.Errorf("no inner state: %s", params)
	}
}

func TestElicitsForm(t *testing.T) {
	for caps, want := range map[string]bool{`{}`: false, `{"elicitation":{}}`: true, `{"elicitation":{"form":{}}}`: true,
		`{"elicitation":{"url":{}}}`: false, `{"elicitation":{"url":{},"form":{}}}`: true, ``: false} {
		if got := elicitsForm(jsontext.Value(caps)); got != want {
			t.Errorf("%s: %v", caps, got)
		}
	}
	if argsDigest(jsontext.Value(`{"b":1, "a":[1,2]}`)) != argsDigest(jsontext.Value(`{"a":[1,2],"b":1}`)) {
		t.Error("digest depends on key order")
	}
}
