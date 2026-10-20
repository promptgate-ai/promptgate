// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// costCSV exports the cost page's range as one row per day and group —
// what finance imports into a spreadsheet.
func (u *UI) costCSV(w http.ResponseWriter, r *http.Request, _ *session) {
	q := r.URL.Query()
	rng, by := pick(q.Get("range"), costRanges, "30d"), pick(q.Get("by"), costGroups, "model")
	loc, _ := u.opts.Snapshot().Config.Budgets.Location() // validated on load
	cur, _ := costSpan(rng, u.now().In(loc))
	first, last := cur.first.Format(time.DateOnly), cur.last.Format(time.DateOnly)
	rows, err := u.opts.Requests.DailyBy(r.Context(), first, last, by)
	if err != nil {
		u.fail(w, "cost export", err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="promptgate-cost-%s-%s-%s.csv"`, by, first, last))
	cw := csv.NewWriter(w)
	head := []string{"day", by}
	if by == "user" {
		head = append(head, "key")
	}
	_ = cw.Write(append(head, "requests", "errors", "input_tokens", "output_tokens", "cache_tokens", "unpriced", "cost_usd"))
	n := strconv.FormatInt
	for _, g := range rows {
		rec := []string{g.Day, cell(g.Group)}
		if by == "user" {
			rec = append(rec, cell(g.Key))
		}
		rec = append(rec, n(g.Requests, 10), n(g.Errors, 10), n(g.Input, 10), n(g.Output, 10), n(g.Cache, 10),
			n(g.Unpriced, 10), strconv.FormatFloat(g.CostUSD, 'f', 6, 64))
		_ = cw.Write(rec)
	}
	cw.Flush()
}

// cell keeps a value from being read as a formula by spreadsheets: model
// names and user ids come from clients.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
