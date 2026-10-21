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
	User, Action string
	Actions      []string
	Rows         []auditRow
	Older        string
}

type auditRow struct{ Time, Full, User, Action, Detail, IP string }

func (u *UI) auditLog(w http.ResponseWriter, r *http.Request, s *session) {
	q := r.URL.Query()
	f := store.AuditFilter{User: q.Get("user"), Action: q.Get("action")}
	f.BeforeID, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	entries, err := u.opts.Accounts.AuditPage(r.Context(), f, pageSize)
	if err != nil {
		u.fail(w, "audit", err)
		return
	}
	actions, err := u.opts.Accounts.AuditActions(r.Context())
	if err != nil {
		u.fail(w, "audit", err)
		return
	}
	loc, _ := u.opts.Snapshot().Config.Budgets.Location() // validated on load
	p := auditPage{User: f.User, Action: f.Action, Actions: actions}
	for _, e := range entries {
		t := e.Time.In(loc)
		p.Rows = append(p.Rows, auditRow{Time: since(e.Time, u.now()), Full: t.Format("2006-01-02 15:04:05 MST"),
			User: e.User, Action: e.Action, Detail: e.Detail, IP: e.IP})
	}
	if len(entries) == pageSize {
		v := url.Values{"before": {strconv.FormatInt(entries[len(entries)-1].ID, 10)}}
		if f.User != "" {
			v.Set("user", f.User)
		}
		if f.Action != "" {
			v.Set("action", f.Action)
		}
		p.Older = u.opts.Mount + "/settings/audit?" + v.Encode()
	}
	u.render(w, r, s, http.StatusOK, "audit", page{Title: "Audit trail", Active: "audit", Data: p})
}
