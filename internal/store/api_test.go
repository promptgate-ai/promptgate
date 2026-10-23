// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

func apiEv(api, method string, status int) event.Event {
	return event.Event{Time: time.Now(), Route: "/repos/acme/app", Provider: api, Model: method, Key: "ci",
		Status: status, Duration: 3 * time.Millisecond, Bytes: 120, Surface: event.SurfaceAPI}
}

func TestAPIRowsStayOutOfModelStats(t *testing.T) {
	cost := func(event.Event) (float64, bool) { return 9, false }
	path := fill(t, Options{Cost: cost}, ev("openai", "gpt", 200, time.Millisecond, 10, 5),
		apiEv("github", "GET", 200), apiEv("github", "POST", 502), apiEv("jira", "GET", 429),
		mcpEv("files", "read", 200, 5*time.Millisecond))
	ctx := context.Background()
	r := reader(t, path)
	if ai, err := r.Stats(ctx, time.Time{}, ""); err != nil || len(ai) != 1 || ai[0].Requests != 1 {
		t.Errorf("model stats = %+v %v", ai, err)
	}
	if mcp, _ := r.MCPStats(ctx, time.Time{}, ""); len(mcp) != 1 || mcp[0].Requests != 1 {
		t.Errorf("mcp stats = %+v", mcp)
	}
	apis, err := r.APIStats(ctx, time.Time{}, "api")
	if err != nil || len(apis) != 2 || apis[0].Group != "github" || apis[0].Requests != 2 || apis[0].Errors != 1 ||
		apis[0].Cost != 0 || apis[0].Unpriced != 0 {
		t.Errorf("api stats by api = %+v %v", apis, err)
	}
	if s, _ := r.APIStats(ctx, time.Time{}, "method"); len(s) != 2 || s[0].Group != "GET" || s[0].Requests != 2 {
		t.Errorf("by method = %+v", s)
	}
	if _, err := r.APIStats(ctx, time.Time{}, "tool"); err == nil {
		t.Error("API stats group by api, method or key")
	}
	rows, err := r.Recent(ctx, Filter{Surface: "api"}, 10)
	if err != nil || len(rows) != 3 || rows[0].Surface != "api" || rows[0].Route != "/repos/acme/app" || *rows[0].Cost != 0 {
		t.Errorf("api rows = %+v %v", rows, err)
	}
}
