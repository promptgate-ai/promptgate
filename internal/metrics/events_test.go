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
