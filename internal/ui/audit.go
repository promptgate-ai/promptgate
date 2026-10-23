// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// auditPage is the audit trail's data.
type auditPage struct {
	Actor, Action string
	Actions       []string
	Rows          []auditRow
	Older         string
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
