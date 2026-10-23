// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"errors"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/ratelimit"
)

func TestLimitDenied(t *testing.T) {
	b, _, s := newTestBus()
	hook := b.LimitDenied()
	hook(ratelimit.Key{Scope: ratelimit.ScopeKey, Name: "ci"})
	hook(ratelimit.Key{Scope: ratelimit.ScopeKey, Name: "ci"})
	hook(ratelimit.Key{Scope: ratelimit.ScopeProvider, Name: "ci"}) // another bucket of the same name
	hook(ratelimit.Key{Scope: ratelimit.ScopeUser, Name: ratelimit.UserName("ci", "alice@example.com")})
	got := drain(s)
	if len(got) != 3 {
		t.Fatalf("got %d events, want 3", len(got))
	}
	if d := got[0].Data; d["scope"] != "key" || d["name"] != "ci" {
		t.Fatalf("key = %+v", d)
	}
	if d := got[1].Data; d["scope"] != "provider" {
		t.Fatalf("provider = %+v", d)
	}
	d := got[2].Data
	if d["scope"] != "user" || d["key"] != "ci" || d["name"] != nil || len(d) != 2 {
		t.Fatalf("user bucket must not name the user: %+v", d)
	}
}

func TestServerHealth(t *testing.T) {
	b, _, s := newTestBus()
	h := b.ServerHealth("github")
	h(false, errors.New(`Post "https://mcp.example.com/mcp?token=s3cret#x": connection refused`))
	h(true, nil)
	got := drain(s)
	if len(got) != 2 || got[0].Type != MCPServerDown || got[1].Type != MCPServerUp || got[1].Data["server"] != "github" {
		t.Fatalf("got %+v", got)
	}
	if e := got[0].Data["error"]; e != `Post "https://mcp.example.com/mcp?…": connection refused` {
		t.Fatalf("error not scrubbed: %v", e)
	}
}

func TestScrub(t *testing.T) {
	for in, want := range map[string]string{
		"plain error":                                "plain error",
		"get https://a.example/x?key=1 failed":       "get https://a.example/x?… failed",
		"http://a/b#frag and https://c/d?e=f&g=h":    "http://a/b?… and https://c/d?…",
		"invalid_grant: refresh token expired (400)": "invalid_grant: refresh token expired (400)",
	} {
		if got := Scrub(in); got != want {
			t.Errorf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
}
