// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// telemetrySignals names what goes to the OTLP collector.
func telemetrySignals(t config.Telemetry) string {
	var on []string
	if t.Traced() {
		on = append(on, fmt.Sprintf("traces %g%%", t.OTLP.Traces.SampleRate()*100))
	}
	if t.MetricsOn() {
		on = append(on, "metrics every "+t.OTLP.Metrics.Interval.String())
	}
	if t.LogsOn() {
		on = append(on, "logs")
	}
	if on == nil {
		return "nothing — every signal is disabled"
	}
	return strings.Join(on, ", ")
}
