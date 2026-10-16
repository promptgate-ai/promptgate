// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// StatusClientClosed marks requests the client abandoned before the
// upstream answered (nginx's 499).
const StatusClientClosed = 499

// Handler serves the agent-proxy routes.
type Handler struct {
	current func() *snapshot.Snapshot
	fwd     *proxy.Forwarder
	observe event.Observer
}

// New returns a Handler reading the live snapshot through current.
func New(current func() *snapshot.Snapshot, fwd *proxy.Forwarder, observe event.Observer) *Handler {
	if observe == nil {
		observe = func(event.Event) {}
	}
	return &Handler{current: current, fwd: fwd, observe: observe}
}

// Register mounts every route below prefix ("" or "/" for the root).
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	prefix = strings.TrimRight(prefix, "/")
	for _, rt := range routes {
		mux.HandleFunc(rt.method+" "+prefix+rt.path, func(w http.ResponseWriter, r *http.Request) {
			h.serve(w, r, rt)
		})
	}
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, rt route) {
	start := time.Now()
	snap := h.current()
	ev := event.Event{Time: start, Route: rt.path}
	// reject answers with PromptGate's own error and still reports the
	// request, so refused traffic is as visible as served traffic.
	reject := func(status int, msg string) {
		writeError(w, rt.family, status, msg)
		ev.Status, ev.Err, ev.Duration = status, errors.New(msg), time.Since(start)
		h.observe(ev)
	}

	dec, err := auth.Decide(snap.Config.Auth.Mode, auth.Credential(r.Header), snap.Keys)
	if err != nil {
		reject(http.StatusUnauthorized, err.Error())
		return
	}
	if dec.Managed != nil {
		ev.Key = dec.Managed.Name
	}

	body, err := readBody(w, r, snap.Config.Server.MaxBodyBytes)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			reject(http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			reject(http.StatusBadRequest, "could not read request body")
		}
		return
	}
	var fields [2]jsonsniff.Field
	if len(body) > 0 && jsonsniff.FindInto(body, fields[:], "model", "stream") == nil {
		ev.Model, _ = fields[0].String(body)
		ev.Stream = fields[1].Bool(body)
	}

	sel, err := selectProvider(snap, rt.family, r.Header.Get(ProviderHeader), ev.Model, dec.PassKey)
	if err != nil {
		reject(http.StatusBadRequest, err.Error())
		return
	}
	p := sel.provider
	ev.Provider, ev.Preset, ev.Model = p.Name, p.Preset, sel.model
	if !compatible(rt.family, p) {
		reject(http.StatusBadRequest, "provider "+p.Name+
			" does not speak the Anthropic Messages API; cross-format translation arrives in v0.2")
		return
	}
	key := dec.PassKey
	if dec.Managed != nil {
		if !dec.Managed.Allows(p.Name) {
			reject(http.StatusForbidden, "key "+ev.Key+" may not use provider "+p.Name)
			return
		}
		if !p.HasServerKey() {
			reject(http.StatusServiceUnavailable, "provider "+p.Name+" has no server-side API key configured")
			return
		}
		key = p.APIKey
	}
	if sel.rewrite {
		quoted, _ := json.Marshal(sel.model)
		body = jsonsniff.Replace(body, fields[0], quoted)
	}

	res, err := h.fwd.Forward(w, r, proxy.Target{
		Provider: p, Path: rt.upstream, RawQuery: r.URL.RawQuery, Body: body,
		APIKey: key, Auth: authScheme(rt.family, p),
		OnResponse: func(h http.Header) io.Writer {
			ev.Tap = usage.NewTap(h.Get("Content-Type"))
			return ev.Tap
		},
	})
	if res.Status == 0 { // failed before any response byte was written
		if r.Context().Err() != nil {
			// The client went away first: nothing to answer, and not the
			// provider's fault. 499 follows the nginx convention.
			ev.Status, ev.Err, ev.Duration = StatusClientClosed, errors.New("client closed request"), time.Since(start)
			h.observe(ev)
			return
		}
		reject(http.StatusBadGateway, "provider "+p.Name+" is unreachable")
		return
	}
	ev.Status, ev.Bytes, ev.TTFB, ev.Duration, ev.Err = res.Status, res.Bytes, res.TTFB, res.Duration, err
	h.observe(ev)
}

// readBody reads at most limit bytes into a buffer sized from
// Content-Length, so typical requests are read with a single allocation.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	if r.Body == nil || r.Method == http.MethodGet {
		return nil, nil
	}
	if r.ContentLength > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	size := r.ContentLength
	if size < 0 {
		size = 4 << 10
	}
	buf := bytes.NewBuffer(make([]byte, 0, size+1)) // +1: EOF without regrowth
	_, err := buf.ReadFrom(http.MaxBytesReader(w, r.Body, limit))
	return buf.Bytes(), err
}
