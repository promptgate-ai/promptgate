// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestIPAllowlistBehindProxy(t *testing.T) {
	msg := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	rules := config.GuardRules{"ip_allowlist": {"allow": []any{"198.51.100.0/24"}}}
	// Without trusted proxies the test client (127.0.0.1) is the client,
	// and its X-Forwarded-For is ignored.
	f := newFixture(t, withGuards(rules, nil))
	res, body := f.do("POST", "/v1/chat/completions", "sk-c", msg, "X-Forwarded-For", "198.51.100.7")
	if res.StatusCode != 403 || !strings.Contains(body, "requests from 127.0.0.1 are not allowed") || f.upstreamHits() != 0 {
		t.Fatalf("spoofed header: %d %s", res.StatusCode, body)
	}
	if g := f.lastGuard(); g != "ip_allowlist: blocked ip_not_allowed" {
		t.Errorf("guard %q", g)
	}
	// Behind a trusted proxy, the address it reports counts.
	f = newFixture(t, func(c *config.Config) {
		withGuards(rules, nil)(c)
		c.Server.TrustedProxies = []string{"127.0.0.1"}
	})
	if res, body := f.do("POST", "/v1/chat/completions", "sk-c", msg, "X-Forwarded-For", "6.6.6.6, 198.51.100.7"); res.StatusCode != 200 {
		t.Errorf("allowed client: %d %s", res.StatusCode, body)
	}
	res, body = f.do("POST", "/v1/messages", "sk-ant-x", `{"model":"claude","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`,
		"X-Forwarded-For", "198.51.100.7, 6.6.6.6")
	if res.StatusCode != 403 || !strings.Contains(body, `"type":"error"`) || !strings.Contains(body, "6.6.6.6") {
		t.Errorf("other client: %d %s", res.StatusCode, body)
	}
}
