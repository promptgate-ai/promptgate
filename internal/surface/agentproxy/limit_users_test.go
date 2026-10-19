// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestUserLimit(t *testing.T) {
	f := newFixture(t, func(c *config.Config) {
		withAliases(c)
		c.Limits.Users = map[string]config.Limit{"*": slow(1), "vip": slow(3)}
		c.Limits.Models = map[string]config.Limit{"claude": slow(2)}
	})
	as := func(key, user, model string) (int, string) {
		t.Helper()
		var hdr []string
		if user != "" {
			hdr = []string{"X-PromptGate-User", user}
		}
		res, body := f.do("POST", "/v1/chat/completions", key, `{"model":"`+model+`"}`, hdr...)
		return res.StatusCode, body
	}
	if code, _ := as(f.key, "alice", "m"); code != 200 {
		t.Fatalf("alice first: %d", code)
	}
	code, body := as(f.key, "alice", "m")
	if code != 429 || !strings.Contains(body, "rate limit exceeded for this user (1/h)") || strings.Contains(body, "alice") {
		t.Fatalf("alice over limit: %d %s", code, body)
	}
	f.mu.Lock()
	if e := f.events[1]; e.Status != 429 || e.User != "alice" || strings.Contains(e.Err.Error(), "alice") {
		t.Errorf("logged rejection must name the user only in its own field: %+v", e)
	}
	f.mu.Unlock()
	// Other users, the same id under another key, and no id at all each pass.
	for _, c := range [][2]string{{f.key, "bob"}, {f.open, "alice"}, {f.key, ""}, {f.key, ""}, {"sk-pass", "alice"}} {
		if code, body := as(c[0], c[1], "m"); code != 200 {
			t.Errorf("%s/%s: %d %s", c[0][:3], c[1], code, body)
		}
	}
	// A named entry overrides "*".
	for i := range 3 {
		if code, _ := as(f.key, "vip", "m"); code != 200 {
			t.Fatalf("vip %d: %d", i, code)
		}
	}
	if code, _ := as(f.key, "vip", "m"); code != 429 {
		t.Errorf("vip over its own limit: %d", code)
	}
	// Refused by a later limit (the alias), the user's token is refunded.
	as(f.key, "m1", "claude")
	as(f.key, "m2", "claude")
	if code, body := as(f.key, "carol", "claude"); code != 429 || !strings.Contains(body, "model claude") {
		t.Fatalf("model limit: %d %s", code, body)
	}
	if code, body := as(f.key, "carol", "m"); code != 200 {
		t.Errorf("carol was charged for a refused request: %d %s", code, body)
	}
}

func TestUserLimitIgnoredKey(t *testing.T) {
	// A key that ignores ids is limited by its key limits only: end users
	// holding it can't spread their traffic over invented ids.
	f := newFixture(t, func(c *config.Config) {
		c.Keys[1].Users = config.UsersIgnore
		c.Limits.Users = map[string]config.Limit{"*": slow(1)}
	})
	for _, u := range []string{"a", "a", "b"} {
		if res, body := f.do("POST", "/v1/chat/completions", f.open, `{"model":"m"}`, "X-PromptGate-User", u); res.StatusCode != 200 {
			t.Errorf("ignored ids must not be limited: %d %s", res.StatusCode, body)
		}
	}
}
