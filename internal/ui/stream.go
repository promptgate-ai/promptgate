// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Live log stream timing.
const (
	streamPoll      = time.Second      // how often new rows are looked for
	streamKeepAlive = 15 * time.Second // comment lines keep proxies from closing
	streamRecheck   = 30 * time.Second // the session is checked again
	maxStreams      = 32               // open streams per UI
	streamBatch     = 200              // rows sent per poll at most
)

// logStream sends requests as the writer logs them, as server-sent
// events of rendered table rows. It reads the log like `promptgate logs
// --follow` — rows after the last id, once a second — so it never
// touches the request path and every row arrives with its id and cost.
func (u *UI) logStream(w http.ResponseWriter, r *http.Request, s *session) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	select {
	case u.streams <- struct{}{}:
		defer func() { <-u.streams }()
	default:
		http.Error(w, "too many live views open", http.StatusServiceUnavailable)
		return
	}
	snap := u.opts.Snapshot()
	loc, _ := snap.Config.Budgets.Location() // validated on load
	lf, bad := parseFilter(r.URL.Query(), snap, u.now())
	if bad != "" {
		http.Error(w, bad, http.StatusBadRequest)
		return
	}
	f := lf.f
	f.Follow, f.BeforeID, f.Since = true, 0, time.Time{}
	f.AfterID, _ = strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if id, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64); err == nil && id > f.AfterID {
		f.AfterID = id // a reconnect resumes where it stopped
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: don't buffer
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()

	poll, alive, recheck := time.NewTicker(streamPoll), time.NewTicker(streamKeepAlive), time.NewTicker(streamRecheck)
	defer poll.Stop()
	defer alive.Stop()
	defer recheck.Stop()
	page := u.pages["logs"].t
	var buf bytes.Buffer
	for {
		select {
		case <-r.Context().Done():
			return
		case <-u.opts.Done:
			return
		case <-recheck.C:
			if u.current(r) == nil {
				fmt.Fprint(w, "event: end\ndata: signed out\n\n")
				fl.Flush()
				return
			}
		case <-alive.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			fl.Flush()
		case <-poll.C:
			rows, err := u.opts.Requests.Recent(r.Context(), f, streamBatch)
			if err != nil {
				u.opts.Log.Warn("ui: live log read failed", "err", err)
				continue
			}
			if len(rows) == streamBatch {
				// More arrived than a person can read: show the newest
				// instead of falling ever further behind.
				newest := f
				newest.Follow = false
				if rows, err = u.opts.Requests.Recent(r.Context(), newest, streamBatch); err != nil {
					continue
				}
				slices.Reverse(rows)
				fmt.Fprint(w, "event: skip\ndata: older requests skipped\n\n")
			}
			now := u.now()
			for _, row := range rows {
				buf.Reset()
				if err := page.ExecuteTemplate(&buf, "log-row", viewRow(row, loc, now)); err != nil {
					u.opts.Log.Error("ui: live log render failed", "err", err)
					return
				}
				fmt.Fprintf(w, "id: %d\nevent: row\n", row.ID)
				for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
					fmt.Fprintf(w, "data: %s\n", line)
				}
				fmt.Fprint(w, "\n")
				f.AfterID = row.ID
			}
			if len(rows) > 0 {
				fl.Flush()
			}
		}
	}
}
