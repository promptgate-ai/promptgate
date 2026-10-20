// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// registerAll mounts the agent proxy at / and the AI Gateway at /gw.
func (h *Engine) registerAll(mux *http.ServeMux) {
	h.Register(mux, "/", AgentProxyRoutes)
	h.Register(mux, "/gw", GatewayRoutes)
}

func (f *fixture) lastEvent() event.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.events) == 0 {
		f.t.Fatal("no event")
	}
	return f.events[len(f.events)-1]
}

func ptrTo[T any](v T) *T { return &v }

// withEndpoints adds a variables endpoint (ticket) and a messages
// endpoint (chat) to the fixture's config.
func withEndpoints(more func(*config.Config)) func(*config.Config) {
	return func(c *config.Config) {
		c.Endpoints = map[string]config.Endpoint{
			"ticket": {
				Model: "openai:gpt-4o-mini", Params: map[string]any{"temperature": 0.2, "max_tokens": 400},
				ClientParams: []string{"max_tokens"},
				System:       "You summarise tickets for {{ product }}.",
				Template:     "Ticket ({{ priority }}): {{ body }}",
				Variables: map[string]config.Variable{
					"product":  {Default: "PromptGate"},
					"priority": {Type: config.VarEnum, Values: []string{"low", "high"}},
					"body":     {Type: config.VarText},
				},
			},
			"chat": {Model: "anthropic:claude-haiku-4-5", System: "Be brief.", Template: "Q: {{ input }}", Stream: ptrTo(false)},
			"off":  {Model: "m", Disabled: true},
		}
		if more != nil {
			more(c)
		}
	}
}

func messagesOf(t *testing.T, body string) []map[string]any {
	t.Helper()
	var b struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return b.Messages
}

func TestGatewayRendersVariables(t *testing.T) {
	f := newFixture(t, withEndpoints(nil))
	res, body := f.do("POST", "/gw/ticket", f.open,
		`{"variables":{"priority":"high","body":"Login fails"},"temperature":1.5,"max_tokens":50,"user":"u1"}`)
	if res.StatusCode != 200 || body != `{"ok":"openai"}` {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	got := f.last()
	var sent map[string]any
	_ = json.Unmarshal([]byte(got.body), &sent)
	msgs := messagesOf(t, got.body)
	if sent["model"] != "gpt-4o-mini" || sent["temperature"] != 0.2 || sent["max_tokens"] != 50.0 || sent["user"] != "u1" ||
		sent["variables"] != nil || len(msgs) != 2 ||
		msgs[0]["role"] != "system" || msgs[0]["content"] != "You summarise tickets for PromptGate." ||
		msgs[1]["role"] != "user" || msgs[1]["content"] != "Ticket (high): Login fails" {
		t.Errorf("upstream got %s", got.body)
	}
	if got.path != "/v1/chat/completions" || got.auth != "Bearer sk-server-openai" {
		t.Errorf("upstream call %+v", got)
	}
	ev := f.lastEvent()
	if g := ev.Extras(); g.Endpoint != "ticket" || len(g.EndpointVersion) != 12 || ev.Route != "/gw/{endpoint}" ||
		res.Header.Get(VersionHeader) != g.EndpointVersion || ev.Model != "gpt-4o-mini" {
		t.Errorf("event %+v, header %q", ev, res.Header.Get(VersionHeader))
	}
}

func TestGatewayRefusals(t *testing.T) {
	f := newFixture(t, withEndpoints(func(c *config.Config) {
		c.Keys[0].Endpoints = []string{"chat"} // the "team" key
	}))
	for _, c := range []struct {
		path, key, body string
		status          int
		want            string
	}{
		{"/gw/ticket", f.open, `{"variables":{"priority":"urgent","extra":1}}`, 400,
			"endpoint ticket: invalid variables: body is required; priority must be one of low, high; extra is not a variable of this endpoint"},
		{"/gw/ticket", f.open, `{"messages":[{"role":"user","content":"hi"}]}`, 400, "takes variables, not messages"},
		{"/gw/chat", f.open, `{"variables":{"x":1}}`, 400, "takes messages, not variables"},
		{"/gw/chat", f.open, `{}`, 400, "messages are required"},
		{"/gw/chat", f.open, `{"messages":[{"role":"user","content":"hi"}],"stream":true}`, 400, "does not stream"},
		{"/gw/nope", f.open, `{}`, 404, `no endpoint named \"nope\"`},
		{"/gw/off", f.open, `{}`, 404, `no endpoint named \"off\"`},
		{"/gw/ticket", f.key, `{"variables":{}}`, 403, "key team may not use endpoint ticket"},
		{"/gw/ticket", "", `{}`, 401, ""},
		{"/gw/ticket", f.open, `[1]`, 400, "must be a JSON object"},
		{"/v1/embeddings", f.open, `{"model":"endpoint:chat","input":"x"}`, 400, "endpoints answer chat requests only"},
	} {
		res, body := f.do("POST", c.path, c.key, c.body)
		if res.StatusCode != c.status || !strings.Contains(body, c.want) || !strings.Contains(body, `"error"`) {
			t.Errorf("%s %s: %d %s", c.path, c.body, res.StatusCode, body)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hits) != 0 {
		t.Errorf("refused requests reached a provider: %+v", f.hits)
	}
}

func TestGatewayWrapsMessages(t *testing.T) {
	f := newFixture(t, withEndpoints(nil))
	// Through the agent proxy, in Anthropic's format: the endpoint's
	// system prompt goes before the client's, each user turn is wrapped.
	res, _ := f.do("POST", "/v1/messages", f.open, `{"model":"endpoint:chat","max_tokens":10,"system":"Mine.",
		"messages":[{"role":"user","content":"why?"},{"role":"assistant","content":"because"},
		{"role":"user","content":[{"type":"text","text":"how?"},{"type":"image","source":{}}]}]}`)
	got := f.last()
	if res.StatusCode != 200 || got.provider != "anthropic" {
		t.Fatalf("%d %+v", res.StatusCode, got)
	}
	var sent struct {
		Model    string           `json:"model"`
		System   string           `json:"system"`
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal([]byte(got.body), &sent)
	parts, _ := sent.Messages[2]["content"].([]any)
	first, _ := parts[0].(map[string]any)
	if sent.Model != "claude-haiku-4-5" || sent.System != "Be brief.\n\nMine." || sent.Messages[0]["content"] != "Q: why?" ||
		sent.Messages[1]["content"] != "because" || first["text"] != "Q: how?" || len(parts) != 2 {
		t.Errorf("upstream got %s", got.body)
	}
	// Through /gw in OpenAI's format: a leading system message.
	f.do("POST", "/gw/chat", f.open, `{"messages":[{"role":"system","content":"Mine."},{"role":"user","content":"hi"}]}`)
	msgs := messagesOf(t, f.last().body)
	if len(msgs) != 3 || msgs[0]["content"] != "Be brief." || msgs[1]["content"] != "Mine." || msgs[2]["content"] != "Q: hi" {
		t.Errorf("openai format: %+v", msgs)
	}
}

func TestEndpointLimitsBudgetsGuardrails(t *testing.T) {
	tr := budget.New(time.UTC, func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 100, true })
	t.Cleanup(tr.Close)
	f := newFixture(t, withEndpoints(func(c *config.Config) {
		c.Budgets = config.Budgets{Endpoints: map[string]config.Budget{"ticket": {DailyTokens: 10}}}
		c.Limits = config.Limits{Endpoints: map[string]config.Limit{"chat": {Requests: config.Rate{N: 1, Per: 3600e9}}}}
		c.Guardrails = config.Guardrails{Endpoints: map[string]config.GuardRules{"ticket": {"keywords": {"words": []any{"falcon"}}}}}
	}), WithBudgets(tr))
	chat := `{"messages":[{"role":"user","content":"hi"}]}`
	if res, _ := f.do("POST", "/gw/chat", f.open, chat); res.StatusCode != 200 {
		t.Fatalf("first chat: %d", res.StatusCode)
	}
	if res, body := f.do("POST", "/gw/chat", f.open, chat); res.StatusCode != 429 || !strings.Contains(body, "rate limit exceeded for endpoint chat (1/h)") {
		t.Errorf("endpoint limit: %d %s", res.StatusCode, body)
	}
	// The keyword guard applies to the ticket endpoint only.
	if res, _ := f.do("POST", "/v1/chat/completions", f.open, `{"model":"m","messages":[{"role":"user","content":"falcon"}]}`); res.StatusCode != 200 {
		t.Errorf("plain proxy traffic is not the endpoint's: %d", res.StatusCode)
	}
	ticket := `{"variables":{"priority":"low","body":"Project falcon"}}`
	if res, body := f.do("POST", "/gw/ticket", f.open, ticket); res.StatusCode != StatusGuardBlocked || !strings.Contains(body, "keyword") {
		t.Errorf("endpoint guardrail: %d %s", res.StatusCode, body)
	}
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":10}}`))
	tr.Observe(event.Event{Time: time.Now(), Provider: "openai", Extra: &event.Extra{Endpoint: "ticket"}, Tap: tap})
	tr.Flush()
	if res, body := f.do("POST", "/gw/ticket", f.open, `{"variables":{"priority":"low","body":"x"}}`); res.StatusCode != 402 ||
		!strings.Contains(body, "budget exceeded for endpoint ticket: daily_tokens 10 tokens") {
		t.Errorf("endpoint budget: %d %s", res.StatusCode, body)
	}
}
