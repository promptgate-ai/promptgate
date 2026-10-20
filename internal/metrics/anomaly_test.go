// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"strings"
	"testing"
)

func TestAnomalyGauge(t *testing.T) {
	active := [][2]string{{"faq", "error_rate"}}
	c := newCollector(t, Options{Anomalies: func() [][2]string { return active }})
	wantLines(t, text(t, c), `promptgate_anomaly{endpoint="faq",signal="error_rate"} 1`)
	active = nil
	if out := text(t, c); strings.Contains(out, `promptgate_anomaly{`) {
		t.Errorf("a resolved anomaly must disappear:\n%s", out)
	}
}
