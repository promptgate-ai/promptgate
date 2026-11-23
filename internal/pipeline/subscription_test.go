// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import "testing"

// TestClaudeSubscriptionToken: Claude Code signed in with a Pro or Max
// subscription sends an OAuth access token as a bearer token. It passes
// through to Anthropic as a bearer token with Claude Code's beta header,
// not as x-api-key, which Anthropic answers with 401.
func TestClaudeSubscriptionToken(t *testing.T) {
	f := newFixture(t, nil) // default provider openai: the token's prefix picks anthropic
	res, body := f.do("POST", "/v1/messages", "sk-ant-oat01-sub", `{"model":"claude-haiku","max_tokens":5,"messages":[]}`,
		"Anthropic-Beta", "oauth-2025-04-20")
	got := f.last()
	if res.StatusCode != 200 || got.provider != "anthropic" {
		t.Fatalf("status=%d body=%s provider=%s", res.StatusCode, body, got.provider)
	}
	if got.auth != "Bearer sk-ant-oat01-sub" || got.apiKey != "" || got.header.Get("Anthropic-Beta") != "oauth-2025-04-20" {
		t.Errorf("upstream saw auth=%q x-api-key=%q beta=%q", got.auth, got.apiKey, got.header.Get("Anthropic-Beta"))
	}
	// An API key keeps going out as x-api-key.
	f.do("POST", "/v1/messages", "sk-ant-api03-key", `{"model":"claude-haiku","max_tokens":5,"messages":[]}`)
	if got := f.last(); got.auth != "" || got.apiKey != "sk-ant-api03-key" {
		t.Errorf("api key: auth=%q x-api-key=%q", got.auth, got.apiKey)
	}
}
