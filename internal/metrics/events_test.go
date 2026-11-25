// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import "testing"

func TestEventCounters(t *testing.T) {
	c := newCollector(t, Options{Events: func() (map[string]uint64, map[string]uint64) {
		return map[string]uint64{"budget.exceeded": 2, "mcp.server_down": 1}, map[string]uint64{"webhook:ops": 7}
	}})
	wantLines(t, text(t, c),
		`promptgate_events_total{type="budget.exceeded"} 2`,
		`promptgate_events_total{type="mcp.server_down"} 1`,
		`promptgate_events_dropped_total{subscriber="webhook:ops"} 7`)
}

func TestWebhookCounters(t *testing.T) {
	c := newCollector(t, Options{Webhooks: func() map[string]WebhookCounts {
		return map[string]WebhookCounts{"ops": {Delivered: 5, Retried: 2, GivenUp: 1, Pending: 3}}
	}})
	wantLines(t, text(t, c),
		`promptgate_webhook_deliveries_total{webhook="ops",result="delivered"} 5`,
		`promptgate_webhook_deliveries_total{webhook="ops",result="retried"} 2`,
		`promptgate_webhook_deliveries_total{webhook="ops",result="given_up"} 1`,
		`promptgate_webhook_deliveries_total{webhook="ops",result="dropped"} 0`,
		`promptgate_webhook_pending{webhook="ops"} 3`)
}
