// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

func mcpEv(server, tool string, status int, dur time.Duration) event.Event {
	return event.Event{Time: time.Now(), Route: "tools/call", Provider: server, Model: tool, Key: "agent",
		Status: status, Duration: dur, Bytes: 50, Surface: event.SurfaceMCP}
}

func TestMCPRowsStayOutOfModelStats(t *testing.T) {
	cost := func(event.Event) (float64, bool) { return 9, false }
	path := fill(t, Options{Cost: cost}, ev("openai", "gpt", 200, time.Millisecond, 10, 5),
		mcpEv("github", "get_issue", 200, 20*time.Millisecond), mcpEv("github", "get_issue", 502, time.Second),
		mcpEv("files", "read", 200, 5*time.Millisecond))
	ctx := context.Background()
	r := reader(t, path)
	ai, err := r.Stats(ctx, time.Time{}, "")
	if err != nil || len(ai) != 1 || ai[0].Requests != 1 {
		t.Errorf("model stats = %+v %v", ai, err)
	}
	day := Day(time.Now(), time.UTC)
	series, err := r.Daily(ctx, day, day)
	if err != nil || len(series) != 1 || series[0].Requests != 1 {
		t.Errorf("daily = %+v %v", series, err)
	}
	tools, err := r.MCPStats(ctx, time.Time{}, "tool")
	if err != nil || len(tools) != 2 || tools[0].Group != "github/get_issue" || tools[0].Requests != 2 || tools[0].Errors != 1 ||
		tools[0].Cost != 0 || tools[0].Unpriced != 0 {
		t.Errorf("mcp stats by tool = %+v %v", tools, err)
	}
	if s, _ := r.MCPStats(ctx, time.Time{}, "server"); len(s) != 2 || s[0].Group != "github" {
		t.Errorf("by server = %+v", s)
	}
	if _, err := r.MCPStats(ctx, time.Time{}, "model"); err == nil {
		t.Error("MCP stats group by server, tool or key")
	}
	rows, err := r.Recent(ctx, Filter{Surface: "mcp"}, 10)
	if err != nil || len(rows) != 3 || rows[0].Surface != "mcp" || rows[0].Cost == nil || *rows[0].Cost != 0 {
		t.Errorf("mcp rows = %+v %v", rows, err)
	}
	if rows, _ := r.Recent(ctx, Filter{Surface: "ai"}, 10); len(rows) != 1 || rows[0].Surface != "ai" {
		t.Errorf("ai rows = %+v", rows)
	}
	if _, err := r.Recent(ctx, Filter{Surface: "web"}, 10); err == nil {
		t.Error("unknown surface must fail")
	}
}
