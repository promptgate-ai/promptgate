// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package telemetry

import (
	"strconv"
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
	var body strings.Builder
	body.Grow(len(e.Route) + len(e.Provider) + len(e.Model) + 24)
	body.WriteString(e.Route)
	body.WriteByte(' ')
	var num [20]byte // numbers through a stack buffer: Itoa would allocate
	body.Write(strconv.AppendInt(num[:0], int64(e.Status), 10))
	if e.Provider != "" || e.Model != "" { // provider/model, either alone
		body.WriteByte(' ')
		body.WriteString(e.Provider)
		if e.Provider != "" && e.Model != "" {
			body.WriteByte('/')
		}
		body.WriteString(e.Model)
	}
	body.WriteByte(' ')
	body.Write(strconv.AppendInt(num[:0], e.Duration.Milliseconds(), 10))
	body.WriteString("ms")
	if e.Err != nil {
		body.WriteString(" — ")
		body.WriteString(e.Err.Error())
	}
	r := otlp.LogRecord{Time: e.Time, Severity: sev, Body: body.String(), Event: "promptgate.request", Attrs: sp.Attrs}
	if traced {
		r.Trace, r.Span = sp.Trace, sp.ID
	}
	return r
}
