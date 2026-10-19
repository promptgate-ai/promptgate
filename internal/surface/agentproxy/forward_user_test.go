// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func TestForwardUserFields(t *testing.T) {
	oa, an, compat := &catalog.Provider{Type: "openai"}, &catalog.Provider{Type: "anthropic"}, &catalog.Provider{Type: "openai-compatible"}
	cases := []struct {
		p          *catalog.Provider
		path, body string
		want       string
	}{
		{oa, "/chat/completions", `{"model":"m"}`, `{"safety_identifier":"u-1","model":"m"}`},
		{oa, "/responses", `{"model":"m"}`, `{"safety_identifier":"u-1","model":"m"}`},
		{oa, "/embeddings", `{"model":"m"}`, `{"user":"u-1","model":"m"}`},
		{oa, "/completions", `{"model":"m"}`, `{"user":"u-1","model":"m"}`},
		{oa, "/chat/completions", `{"model":"m","user":"own"}`, `{"model":"m","user":"own"}`},
		{oa, "/chat/completions", `{"safety_identifier":"own"}`, `{"safety_identifier":"own"}`},
		{oa, "/models", `{}`, `{}`},
		{an, "/messages", `{"model":"m"}`, `{"metadata":{"user_id":"u-1"},"model":"m"}`},
		{an, "/messages", `{"metadata":{"x":1}}`, `{"metadata":{"x":1}}`},
		{an, "/messages/count_tokens", `{"model":"m"}`, `{"model":"m"}`},
		{compat, "/chat/completions", `{"model":"m"}`, `{"model":"m"}`},
		{oa, "/chat/completions", `not json`, `not json`},
		{oa, "/chat/completions", `{}`, `{"safety_identifier":"u-1"}`},
	}
	for _, c := range cases {
		if got := string(forwardUser([]byte(c.body), c.p, c.path, func() string { return "u-1" })); got != c.want {
			t.Errorf("%s %s %s: %s", c.p.Type, c.path, c.body, got)
		}
	}
	if got := string(forwardUser([]byte(`{}`), oa, "/chat/completions", func() string { return "" })); got != `{}` {
		t.Errorf("no id: %s", got)
	}
	called := false
	forwardUser([]byte(`{}`), compat, "/chat/completions", func() string { called = true; return "u-1" })
	if called {
		t.Error("the id must not be computed for providers without a field")
	}
}

func TestForwardUserEndToEnd(t *testing.T) {
	forward := func(mode string) func(*config.Config) {
		return func(c *config.Config) {
			withAliases(c)
			c.Users.Forward, c.Users.HashKey = mode, "0123456789abcdef"
		}
	}
	f := newFixture(t, forward("plain"))
	hdr := []string{"X-PromptGate-User", "alice"}
	f.do("POST", "/v1/chat/completions", f.key, `{"model":"gpt-4o","messages":[]}`, hdr...)
	if b := f.last().body; !strings.Contains(b, `"safety_identifier":"alice"`) {
		t.Errorf("openai: %s", b)
	}
	f.do("POST", "/v1/messages", f.key, claudeMsg, hdr...)
	if b := f.last().body; !strings.Contains(b, `"metadata":{"user_id":"alice"}`) {
		t.Errorf("anthropic: %s", b)
	}
	// Translated: an Anthropic client on an OpenAI model.
	f.do("POST", "/v1/messages", f.key, `{"model":"openai:gpt-4o","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`, hdr...)
	if got := f.last(); got.provider != "openai" || !strings.Contains(got.body, `"safety_identifier":"alice"`) {
		t.Errorf("translated: %s %s", got.provider, got.body)
	}
	// Anthropic's own OpenAI-compatible endpoint has no user field: nothing is set.
	f.do("POST", "/v1/chat/completions", f.key, `{"model":"claude","messages":[]}`, hdr...)
	if got := f.last(); got.provider != "anthropic" || strings.Contains(got.body, "alice") {
		t.Errorf("anthropic chat endpoint: %s %s", got.provider, got.body)
	}
	// The id from the client's own field is forwarded as it came.
	f.do("POST", "/v1/chat/completions", f.key, `{"model":"gpt-4o","user":"bob","messages":[]}`)
	if b := f.last().body; strings.Contains(b, "safety_identifier") || !strings.Contains(b, `"user":"bob"`) {
		t.Errorf("client value: %s", b)
	}

	f = newFixture(t, forward("hashed"))
	f.do("POST", "/v1/chat/completions", f.key, `{"model":"gpt-4o","messages":[]}`, hdr...)
	if b := f.last().body; !strings.Contains(b, `"safety_identifier":"u_`) || strings.Contains(b, "alice") || f.lastUser() != "alice" {
		t.Errorf("hashed forward, plain log: %s (logged %s)", b, f.lastUser())
	}
	f = newFixture(t, forward("off"))
	f.do("POST", "/v1/chat/completions", f.key, `{"model":"gpt-4o","messages":[]}`, hdr...)
	if b := f.last().body; b != `{"model":"gpt-4o","messages":[]}` {
		t.Errorf("off must forward the body unchanged: %s", b)
	}
}
