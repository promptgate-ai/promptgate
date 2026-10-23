// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/netguard"
)

func TestAPIMetrics(t *testing.T) {
	c := newCollector(t, Options{})
	api := func(name, method string, status int, err error) event.Event {
		return event.Event{Time: time.Now(), Route: "/x", Provider: name, Model: method, Key: "ci",
			Status: status, Duration: 20 * time.Millisecond, Surface: event.SurfaceAPI, Err: err}
	}
	c.Observe(api("github", "GET", 200, nil))
	c.Observe(api("github", "GET", 200, nil))
	c.Observe(api("jira", "POST", 502, fmt.Errorf("wrapped: %w", &netguard.BlockedError{Host: "x"})))
	got := text(t, c)
	for _, want := range []string{
		`promptgate_api_requests_total{api="github",method="GET",key="ci",status="200"} 2`,
		`promptgate_api_requests_total{api="jira",method="POST",key="ci",status="502"} 1`,
		`promptgate_api_request_duration_seconds_count{api="github"} 2`,
		`promptgate_ssrf_blocked_total{surface="api"} 1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(got, `promptgate_requests_total{route="/x"`) || strings.Contains(got, `promptgate_mcp_requests_total{method="/x"`) {
		t.Error("API requests must not count as model or MCP requests")
	}
}
