// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/identity"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// pageSize is how many requests a log page shows.
const pageSize = 100

// logFilter is the filter form: what was typed, and the store filter.
type logFilter struct {
	Since, Status, Provider, Model, Key, User, Endpoint, Session, Surface string
	f                                                                     store.Filter
}

// windows are the "since" choices; "" is all of the log.
var windows = []struct{ Key, Label string }{{"1h", "Last hour"}, {"24h", "Last 24 hours"}, {"7d", "Last 7 days"}, {"all", "Everything"}}

// parseFilter reads the filter from the query. A user id is matched the
// way it is logged (hashed with users.log: hashed).
func parseFilter(q url.Values, snap *snapshot.Snapshot, now time.Time) (logFilter, string) {
	lf := logFilter{Since: q.Get("since"), Status: strings.TrimSpace(q.Get("status")),
		Provider: strings.TrimSpace(q.Get("provider")), Model: strings.TrimSpace(q.Get("model")),
		Key: strings.TrimSpace(q.Get("key")), User: strings.TrimSpace(q.Get("user")),
		Endpoint: strings.TrimSpace(q.Get("endpoint")), Session: strings.TrimSpace(q.Get("session")),
		Surface: strings.TrimSpace(q.Get("surface"))}
	if !slices.ContainsFunc(windows, func(w struct{ Key, Label string }) bool { return w.Key == lf.Since }) {
		lf.Since = "24h"
	}
	f := store.Filter{Status: lf.Status, Provider: lf.Provider, Model: lf.Model, Key: lf.Key,
		Endpoint: lf.Endpoint, Session: lf.Session, Surface: lf.Surface}
	switch lf.Since {
	case "1h":
		f.Since = now.Add(-time.Hour)
	case "24h":
		f.Since = now.Add(-24 * time.Hour)
	case "7d":
		f.Since = now.Add(-7 * 24 * time.Hour)
	}
	if lf.User != "" {
		f.User = snap.Users.Logged(identity.User{ID: lf.User})
		if strings.HasPrefix(lf.User, "u_") { // already as logged
			f.User = lf.User
		}
	}
	f.BeforeID, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	lf.f = f
	if err := f.Validate(); err != nil {
		return lf, err.Error()
	}
	return lf, ""
}

// query is the filter as URL parameters, without paging.
func (lf logFilter) query() url.Values {
	v := url.Values{}
	for k, s := range map[string]string{"since": lf.Since, "status": lf.Status, "provider": lf.Provider, "model": lf.Model,
		"key": lf.Key, "user": lf.User, "endpoint": lf.Endpoint, "session": lf.Session, "surface": lf.Surface} {
		if s != "" && !(k == "since" && s == "24h") {
			v.Set(k, s)
		}
	}
	return v
}

// logRow is one request as the table shows it.
type logRow struct {
	ID                                    int64
	Time, Date, Tone, Status              string
	Provider, Model, Endpoint, Key, User  string
	Tokens, Cost, Duration, TTFB, Error   string
	Stream, Cache, Fallback, Guard, Route bool
}

func viewRow(r store.Row, loc *time.Location, now time.Time) logRow {
	t := r.Time.In(loc)
	v := logRow{ID: r.ID, Time: t.Format("15:04:05"), Date: t.Format("2006-01-02 15:04:05 MST"),
		Status: strconv.Itoa(r.Status), Tone: tone(r.Status), Provider: r.Provider, Model: r.Model,
		Endpoint: r.Endpoint, Key: r.Key, User: r.User, Duration: millis(r.Duration), TTFB: millis(r.TTFB),
		Tokens: count(r.Input) + " → " + count(r.Output), Cost: "—", Error: r.Error,
		Stream: r.Stream, Cache: r.CacheHit, Fallback: r.Fallback != "", Guard: r.Guard != "", Route: r.Rule != ""}
	if y, m, d := t.Date(); y != now.In(loc).Year() || m != now.In(loc).Month() || d != now.In(loc).Day() {
		v.Time = t.Format("2 Jan 15:04")
	}
	if r.Status == 0 {
		v.Status = "—"
	}
	if r.Cost != nil {
		v.Cost = usd(*r.Cost)
	}
	switch r.Surface {
	case "mcp": // provider and model are the MCP server and tool
		v.Tokens, v.Cost = "MCP", "—"
	case "api": // provider and model are the API and the method
		v.Tokens, v.Cost = "API", "—"
	}
	return v
}

func tone(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "ok"
	case status >= 400 && status < 500:
		return "warn"
	}
	return "err"
}

// logsPage is the log list's data.
type logsPage struct {
	Filter  logFilter
	Windows []struct{ Key, Label string }
	Error   string
	Rows    []logRow
	Older   string // URL of the next page; "" on the last
	Stream  string // URL of the live stream for this filter
	Zone    string
	Choices map[string][]string // datalist values per field
	Bodies  bool                // logging.bodies is on
}

func (u *UI) logs(w http.ResponseWriter, r *http.Request, s *session) {
	snap := u.opts.Snapshot()
	loc, _ := snap.Config.Budgets.Location() // validated on load
	now := u.now()
	lf, bad := parseFilter(r.URL.Query(), snap, now)
	p := logsPage{Filter: lf, Windows: windows, Error: bad, Zone: loc.String(), Choices: choices(snap),
		Bodies: snap.Config.Logging.Bodies}
	if bad == "" {
		rows, err := u.opts.Requests.Recent(r.Context(), lf.f, pageSize)
		if err != nil {
			u.fail(w, "logs", err)
			return
		}
		for _, row := range rows {
			p.Rows = append(p.Rows, viewRow(row, loc, now))
		}
		q := lf.query()
		if len(rows) == pageSize {
			q.Set("before", strconv.FormatInt(rows[len(rows)-1].ID, 10))
			p.Older = u.opts.Mount + "/logs?" + q.Encode()
			q.Del("before")
		}
		if lf.f.BeforeID == 0 { // live only on the first page
			after := int64(0)
			if len(rows) > 0 {
				after = rows[0].ID
			}
			q.Set("after", strconv.FormatInt(after, 10))
			p.Stream = u.opts.Mount + "/logs/stream?" + q.Encode()
		}
	}
	u.render(w, r, s, http.StatusOK, "logs", page{Title: "Logs", Active: "logs", Data: p})
}

// choices offers the configured names in the filter fields.
func choices(snap *snapshot.Snapshot) map[string][]string {
	c := snap.Config
	out := map[string][]string{}
	for _, k := range c.Keys {
		out["key"] = append(out["key"], k.Name)
	}
	for n := range c.Endpoints {
		out["endpoint"] = append(out["endpoint"], n)
	}
	for n := range c.Providers {
		out["provider"] = append(out["provider"], n)
	}
	for n := range snap.Aliases {
		out["model"] = append(out["model"], n)
	}
	for _, v := range out {
		slices.Sort(v)
	}
	out["status"] = []string{"2xx", "4xx", "5xx", "401", "402", "403", "429", "502"}
	return out
}
