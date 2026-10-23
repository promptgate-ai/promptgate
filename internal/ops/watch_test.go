// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

func TestWatchGuardBlocks(t *testing.T) {
	b, c, s := newTestBus()
	obs := Watch(b)
	e := event.Event{Surface: event.SurfaceAI, Route: "/v1/chat/completions", Key: "ci", Status: 400,
		Guard: "secrets: blocked aws_access_key×2 [system]; pii: masked email×2; injection: blocked jailbreak"}
	e.Ext().Endpoint = "support"
	obs(e)
	obs(e) // same key and guards within the minute: held back
	got := drain(s)
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(got), got)
	}
	d := got[0].Data
	if got[0].Type != GuardrailBlocked || d["guard"] != "secrets" || d["kind"] != "aws_access_key" ||
		d["key"] != "ci" || d["endpoint"] != "support" || d["surface"] != "ai" || d["status"] != 400 {
		t.Fatalf("first = %+v", d)
	}
	if got[1].Data["guard"] != "injection" || got[1].Data["kind"] != "jailbreak" {
		t.Fatalf("second = %+v", got[1].Data)
	}
	c.t = c.t.Add(time.Minute)
	obs(event.Event{Surface: event.SurfaceMCP, Route: "tools/call", Provider: "github", Key: "ci",
		Guard: "secrets: blocked github_token"})
	obs(event.Event{Surface: event.SurfaceAPI, Provider: "stripe", Key: "ci", Guard: "pii: blocked iban"})
	got = drain(s)
	if len(got) != 2 || got[0].Data["server"] != "github" || got[0].Data["repeated"] != 1 ||
		got[1].Data["api"] != "stripe" {
		t.Fatalf("mcp/api = %+v", got)
	}
	obs(event.Event{Surface: event.SurfaceAI, Guard: "pii: masked email; secrets: logged aws_access_key"})
	if n := len(drain(s)); n != 0 {
		t.Fatalf("non-blocking findings fired %d events", n)
	}
}

func TestWatchProviderFailing(t *testing.T) {
	b, c, s := newTestBus()
	obs := Watch(b)
	fail := event.Event{Surface: event.SurfaceAI, Provider: "anthropic", Status: 529}
	for range FailingAfter - 1 {
		obs(fail)
	}
	if n := len(drain(s)); n != 0 {
		t.Fatalf("fired before %d failures", FailingAfter)
	}
	obs(fail)
	obs(fail) // already failing: no second event
	got := drain(s)
	if len(got) != 1 || got[0].Type != ProviderFailing || got[0].Data["provider"] != "anthropic" ||
		got[0].Data["failures"] != FailingAfter || got[0].Data["last_error"] != "529" {
		t.Fatalf("failing = %+v", got)
	}
	c.t = c.t.Add(90 * time.Second)
	obs(event.Event{Surface: event.SurfaceAI, Provider: "anthropic", Status: 200, Time: c.t})
	obs(event.Event{Surface: event.SurfaceAI, Provider: "anthropic", Status: 200, Time: c.t})
	got = drain(s)
	if len(got) != 1 || got[0].Type != ProviderRecovered || got[0].Data["down_seconds"] != 90 {
		t.Fatalf("recovered = %+v", got)
	}
}

func TestWatchProviderFallbacks(t *testing.T) {
	b, _, s := newTestBus()
	obs := Watch(b)
	for range FailingAfter {
		// anthropic failed, openai served; groq was only rate-limited
		// locally and mistral answered 429: neither counts.
		obs(event.Event{Surface: event.SurfaceAI, Provider: "openai", Status: 200,
			Fallback: "groq rate-limited, mistral 429, anthropic 503, azure refused the request"})
	}
	got := drain(s)
	if len(got) != 1 || got[0].Data["provider"] != "anthropic" || got[0].Data["last_error"] != "503" {
		t.Fatalf("got %+v", got)
	}
	for range FailingAfter {
		obs(event.Event{Surface: event.SurfaceAI, Provider: "gemini", Status: 503,
			Fallback: "gemini unreachable"}) // the same provider twice in one request counts once
	}
	if got := drain(s); len(got) != 1 || got[0].Data["provider"] != "gemini" {
		t.Fatalf("gemini = %+v", got)
	}
}

func TestWatchProviderIgnores(t *testing.T) {
	b, _, s := newTestBus()
	obs := Watch(b)
	for range FailingAfter {
		obs(event.Event{Surface: event.SurfaceAI, Provider: "openai", Status: 502})
	}
	drain(s)
	// A client that went away, a request refused before any provider,
	// and MCP traffic say nothing about the provider.
	obs(event.Event{Surface: event.SurfaceAI, Provider: "openai", Status: 499})
	obs(event.Event{Surface: event.SurfaceAI, Status: 402})
	obs(event.Event{Surface: event.SurfaceMCP, Provider: "openai", Status: 200})
	if got := drain(s); len(got) != 0 {
		t.Fatalf("recovered early: %+v", got)
	}
	obs(event.Event{Surface: event.SurfaceAI, Provider: "openai", Status: 400}) // the provider answered
	if got := drain(s); len(got) != 1 || got[0].Type != ProviderRecovered {
		t.Fatalf("got %+v", got)
	}
}

func BenchmarkWatchHealthy(b *testing.B) {
	obs := Watch(New())
	e := event.Event{Surface: event.SurfaceAI, Provider: "openai", Status: 200}
	b.ReportAllocs()
	for b.Loop() {
		obs(e)
	}
}
