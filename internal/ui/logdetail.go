// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// logDetail is one request's page.
type logDetail struct {
	Row                logRow
	Facts              [][2]string
	Links              []link
	Guard, Fallback    string
	Request, Response  string
	HasBodies, Logging bool // the row has bodies; logging.bodies is on now
	Sealed             bool // the bodies are encrypted with another key
}

type link struct{ Label, Href string }

func (u *UI) logDetail(w http.ResponseWriter, r *http.Request, s *session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		u.notFound(w, r, s)
		return
	}
	row, req, resp, err := u.opts.Requests.Get(r.Context(), id)
	if errors.Is(err, store.ErrNoRow) {
		u.notFound(w, r, s)
		return
	}
	sealed := errors.Is(err, store.ErrSealed) // the row still shows
	if err != nil && !sealed {
		u.fail(w, "log entry", err)
		return
	}
	snap := u.opts.Snapshot()
	loc, _ := snap.Config.Budgets.Location() // validated on load
	v := viewRow(row, loc, u.now())
	d := logDetail{Row: v, Guard: row.Guard, Fallback: row.Fallback, HasBodies: req != nil || resp != nil,
		Logging: snap.Config.Logging.Bodies, Sealed: sealed, Request: pretty(req), Response: pretty(resp)}
	yes := map[bool]string{true: "yes", false: "no"}
	d.Facts = [][2]string{
		{"Time", v.Date}, {"Route", row.Route}, {"Status", v.Status},
		{"Provider", row.Provider}, {"Model", row.Model},
		{"Key", or(row.Key, "— (provider key)")}, {"End user", or(row.User, "—")},
		{"Streamed", yes[row.Stream]}, {"Time to first byte", v.TTFB}, {"Duration", v.Duration},
		{"Response size", count(row.Bytes) + " bytes"},
		{"Tokens in / out / cached", count(row.Input) + " / " + count(row.Output) + " / " + count(row.Cache)},
		{"Cost", v.Cost},
	}
	if row.Endpoint != "" {
		d.Facts = append(d.Facts, [2]string{"Endpoint", row.Endpoint + " · version " + row.EndpointVersion},
			[2]string{"Route rule", or(row.Rule, "—")}, [2]string{"Answer cache", map[bool]string{true: "hit", false: "miss"}[row.CacheHit]})
	}
	if row.Session != "" {
		d.Facts = append(d.Facts, [2]string{"Session", row.Session})
	}
	logs := u.opts.Mount + "/logs?since=all&"
	for _, l := range []struct{ label, field, value string }{
		{"Same key", "key", row.Key}, {"Same end user", "user", row.User}, {"Same endpoint", "endpoint", row.Endpoint},
		{"Same session", "session", row.Session}, {"Same model", "model", row.Model},
	} {
		if l.value != "" {
			d.Links = append(d.Links, link{l.label, logs + l.field + "=" + url.QueryEscape(l.value)})
		}
	}
	u.render(w, r, s, http.StatusOK, "log", page{Title: "Request " + strconv.FormatInt(id, 10), Active: "logs", Data: d})
}

// pretty indents JSON bodies; anything else (a streamed answer) is
// shown as it is.
func pretty(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var out bytes.Buffer
	if json.Valid(b) && json.Indent(&out, b, "", "  ") == nil {
		return out.String()
	}
	return string(b)
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
