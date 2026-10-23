// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// auditPage is the audit trail's data.
type auditPage struct {
	Actor, Action string
	Actions       []string
	Rows          []auditRow
	Older         string
	// Chain is the hash chain's state: Status ok, err or info, and
	// what it means.
	Chain struct{ Status, Text, Head string }
	// CSV and JSONL download the entries the filters select.
	CSV, JSONL string
}

type auditRow struct {
	Seq                                   int64
	Time, Full, Actor, Action, Detail, IP string
}

func (u *UI) auditLog(w http.ResponseWriter, r *http.Request, s *session) {
	q := r.URL.Query()
	f := store.AuditFilter{Actor: q.Get("actor"), Action: q.Get("action")}
	f.BeforeSeq, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	entries, err := u.opts.Audit.Page(r.Context(), f, pageSize)
	if err != nil {
		u.fail(w, "audit", err)
		return
	}
	actions, err := u.opts.Audit.Actions(r.Context())
	if err != nil {
		u.fail(w, "audit", err)
		return
	}
	loc, _ := u.opts.Snapshot().Config.Budgets.Location() // validated on load
	p := auditPage{Actor: f.Actor, Action: f.Action, Actions: actions}
	p.Chain.Status, p.Chain.Text, p.Chain.Head = u.chainState(r)
	for _, x := range []struct {
		dst    *string
		format string
	}{{&p.CSV, audit.FormatCSV}, {&p.JSONL, audit.FormatJSONL}} {
		ev := url.Values{"format": {x.format}}
		if f.Actor != "" {
			ev.Set("actor", f.Actor)
		}
		if f.Action != "" {
			ev.Set("action", f.Action)
		}
		*x.dst = u.opts.Mount + "/settings/audit/export?" + ev.Encode()
	}
	for _, e := range entries {
		t := e.Time.In(loc)
		p.Rows = append(p.Rows, auditRow{Seq: e.Seq, Time: since(e.Time, u.now()), Full: t.Format("2006-01-02 15:04:05 MST"),
			Actor: e.Actor, Action: e.Action, Detail: e.Detail, IP: e.IP})
	}
	if len(entries) == pageSize {
		v := url.Values{"before": {strconv.FormatInt(entries[len(entries)-1].Seq, 10)}}
		if f.Actor != "" {
			v.Set("actor", f.Actor)
		}
		if f.Action != "" {
			v.Set("action", f.Action)
		}
		p.Older = u.opts.Mount + "/settings/audit?" + v.Encode()
	}
	u.render(w, r, s, http.StatusOK, "audit", page{Title: "Audit trail", Active: "audit", Data: p})
}

// chainState verifies the trail for the page's banner.
func (u *UI) chainState(r *http.Request) (status, text, head string) {
	c, err := u.opts.Audit.Verify(r.Context())
	switch {
	case err != nil:
		return "info", "The chain can't be checked: " + err.Error(), ""
	case !c.OK():
		return "err", fmt.Sprintf("The chain is broken at entry #%d: %s. Entries from there on can't be trusted.", c.BrokenAt, c.Problem), ""
	case c.Entries == 0 || c.Unanchored == c.Entries:
		return "info", "Nothing signed yet: the next change starts the chain.", ""
	}
	text = fmt.Sprintf("The chain is intact: %d entries, #%d–#%d, each signed and linked to the one before.", c.Entries, c.First, c.Last)
	if c.PrunedTo > 0 {
		text += fmt.Sprintf(" Entries up to #%d were deleted by audit.retention.", c.PrunedTo)
	}
	return "ok", text, fmt.Sprintf("#%d %x", c.Last, c.Head)
}

// auditExport downloads the filtered trail with every field, oldest
// first, and records that it did.
func (u *UI) auditExport(w http.ResponseWriter, r *http.Request, s *session) {
	q := r.URL.Query()
	format := q.Get("format")
	if format != audit.FormatCSV && format != audit.FormatJSONL {
		http.NotFound(w, r)
		return
	}
	f := store.AuditFilter{Actor: q.Get("actor"), Action: q.Get("action")}
	h := w.Header()
	h.Set("Content-Type", map[string]string{audit.FormatCSV: "text/csv; charset=utf-8", audit.FormatJSONL: "application/x-ndjson"}[format])
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", `attachment; filename="`+audit.FileName(format, u.now())+`"`)
	n, err := u.opts.Audit.Export(r.Context(), w, format, f)
	if err != nil {
		u.opts.Log.Error("ui: audit export failed", "err", err)
		return // headers are out: the download ends short
	}
	u.audit(r, s.user, "audit.exported", fmt.Sprintf("%d entries as %s", n, format))
}
