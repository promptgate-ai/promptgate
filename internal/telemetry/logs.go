// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package telemetry

import (
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/otlp"
)

// record is a request as a log record: a one-line summary like the
// console's, the span's attributes, and the span's ids when it was
// traced, so a backend links the two. Never the content of a request.
func record(e event.Event, sp otlp.Span, traced bool) otlp.LogRecord {
	sev := otlp.SeverityInfo
	switch {
	case e.Status >= 500 || e.Status == 0 && e.Err != nil:
		sev = otlp.SeverityError
	case e.Status >= 400:
		sev = otlp.SeverityWarn
	}
	body := fmt.Sprintf("%s %d", e.Route, e.Status)
	if target := strings.Trim(e.Provider+"/"+e.Model, "/"); target != "" {
		body += " " + target
	}
	body += fmt.Sprintf(" %dms", e.Duration.Milliseconds())
	if e.Err != nil {
		body += " — " + e.Err.Error()
	}
	r := otlp.LogRecord{Time: e.Time, Severity: sev, Body: body, Event: "promptgate.request", Attrs: sp.Attrs}
	if traced {
		r.Trace, r.Span = sp.Trace, sp.ID
	}
	return r
}
