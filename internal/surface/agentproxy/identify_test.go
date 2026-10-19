// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func (f *fixture) lastUser() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.events[len(f.events)-1].User
}

const (
	chatMsg   = `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	claudeMsg = `{"model":"claude-x","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`
)

func TestUserFromHeaderAndBody(t *testing.T) {
	f := newFixture(t, nil)
	cases := []struct {
		path, body, header, want string
	}{
		{"/v1/chat/completions", chatMsg, "alice", "alice"},
		{"/v1/chat/completions", `{"model":"gpt-4o","user":"oa-7","messages":[]}`, "", "oa-7"},
		{"/v1/chat/completions", `{"model":"gpt-4o","user":"oa-7","safety_identifier":"safe-7","messages":[]}`, "", "safe-7"},
		{"/v1/messages", `{"model":"claude-x","metadata":{"user_id":"an-7"},"messages":[]}`, "", "an-7"},
		{"/v1/chat/completions", `{"model":"gpt-4o","user":"bad id","messages":[]}`, "", ""},
		{"/v1/chat/completions", chatMsg, "", ""},
	}
	for _, c := range cases {
		var hdr []string
		if c.header != "" {
			hdr = []string{"X-PromptGate-User", c.header}
		}
		res, body := f.do("POST", c.path, f.key, c.body, hdr...)
		if res.StatusCode != 200 || f.lastUser() != c.want {
			t.Errorf("%s %s: %d %s user %q", c.path, c.body, res.StatusCode, body, f.lastUser())
		}
		// The header never reaches a provider; body fields are theirs and stay.
		if got := f.last(); got.header.Get("X-PromptGate-User") != "" || !strings.Contains(got.body, `"model"`) {
			t.Errorf("forwarded %v %s", got.header, got.body)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(f.hits[4].body, `"user":"bad id"`) {
		t.Error("an invalid body value is forwarded unchanged")
	}
}

func TestUserPolicies(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		c.Keys[0].Users = config.UsersRequired // team
		c.Keys[1].Users = config.UsersIgnore   // open
	})
	res, body := f.do("POST", "/v1/chat/completions", f.key, chatMsg)
	if res.StatusCode != 400 || !strings.Contains(body, `"type":"invalid_request_error"`) ||
		!strings.Contains(body, "this key requires a user id: send it in the X-PromptGate-User header") || f.upstreamHits() != 0 {
		t.Fatalf("required, openai: %d %s", res.StatusCode, body)
	}
	if f.lastUser() != "" || !strings.Contains(f.events[0].Err.Error(), "requires a user id") || f.events[0].Key != "team" {
		t.Errorf("rejection event %+v", f.events[0])
	}
	res, body = f.do("POST", "/v1/messages", f.key, claudeMsg)
	if res.StatusCode != 400 || !strings.Contains(body, `"type":"error"`) || !strings.Contains(body, "requires a user id") {
		t.Errorf("required, anthropic: %d %s", res.StatusCode, body)
	}
	if res, _ := f.do("POST", "/v1/chat/completions", f.key, chatMsg, "X-PromptGate-User", "alice"); res.StatusCode != 200 || f.lastUser() != "alice" {
		t.Errorf("required with id: %d", res.StatusCode)
	}
	// A key held by end users can't claim an id.
	if res, _ := f.do("POST", "/v1/chat/completions", f.open, `{"model":"gpt-4o","user":"x","messages":[]}`,
		"X-PromptGate-User", "alice"); res.StatusCode != 200 || f.lastUser() != "" {
		t.Errorf("ignore: %d %q", res.StatusCode, f.lastUser())
	}
	res, body = f.do("POST", "/v1/chat/completions", "sk-pass", chatMsg, "X-PromptGate-User", "not valid")
	if res.StatusCode != 400 || !strings.Contains(body, "invalid user id in X-PromptGate-User") {
		t.Errorf("invalid header: %d %s", res.StatusCode, body)
	}
}

func TestUserConfigured(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		c.Users.Header, c.Users.Sources = "X-End-User", []string{"header"}
		c.Users.Log, c.Users.HashKey = "hashed", "0123456789abcdef"
		c.Users.Passthrough = config.UsersRequired
	})
	res, body := f.do("POST", "/v1/chat/completions", "sk-pass", `{"model":"gpt-4o","user":"oa-7","messages":[]}`)
	if res.StatusCode != 400 || !strings.Contains(body, "send it in the X-End-User header") {
		t.Fatalf("passthrough required, body not a source: %d %s", res.StatusCode, body)
	}
	res, _ = f.do("POST", "/v1/chat/completions", "sk-pass", chatMsg, "X-End-User", "alice", "X-Request-Tag", "keep")
	user := f.lastUser()
	if res.StatusCode != 200 || len(user) != 18 || !strings.HasPrefix(user, "u_") {
		t.Errorf("hashed log: %d %q", res.StatusCode, user)
	}
	if h := f.last().header; h.Get("X-End-User") != "" || h.Get("X-Request-Tag") != "keep" {
		t.Errorf("custom user header must be withheld, others kept: %v", h)
	}
	// Turned off: nothing is read or required, the header is still withheld.
	f = newFixture(t, func(c *config.Config) { c.Users.Sources = []string{} })
	if res, _ := f.do("POST", "/v1/chat/completions", f.key, chatMsg, "X-PromptGate-User", "not valid"); res.StatusCode != 200 ||
		f.lastUser() != "" || f.last().header.Get("X-PromptGate-User") != "" {
		t.Errorf("off: %d %q", res.StatusCode, f.lastUser())
	}
}
