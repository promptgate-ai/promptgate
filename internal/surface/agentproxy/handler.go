// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// Event describes one handled request; observers log or meter it.
type Event struct {
	Route    string
	Provider string
	Model    string
	Key      string // pg_ key name; empty for passthrough
	Stream   bool
	Status   int
	Bytes    int64
	TTFB     time.Duration
	Duration time.Duration
	Err      error
}

// Observer receives an Event after every forwarded request. It runs on
// the request goroutine and must not block — enqueue, don't write.
type Observer func(Event)

// Handler serves the agent-proxy routes.
type Handler struct {
	current func() *snapshot.Snapshot
	fwd     *proxy.Forwarder
	observe Observer
}

// New returns a Handler reading the live snapshot through current.
func New(current func() *snapshot.Snapshot, fwd *proxy.Forwarder, observe Observer) *Handler {
	if observe == nil {
		observe = func(Event) {}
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
	snap := h.current()
	cred := auth.Credential(r.Header)
	dec, err := auth.Decide(snap.Config.Auth.Mode, cred, snap.Keys)
	if err != nil {
		writeError(w, rt.family, http.StatusUnauthorized, err.Error())
		return
	}

	body, err := readBody(w, r, snap.Config.Server.MaxBodyBytes)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, rt.family, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			writeError(w, rt.family, http.StatusBadRequest, "could not read request body")
		}
		return
	}
	var fields [2]jsonsniff.Field
	model, stream := "", false
	if len(body) > 0 && jsonsniff.FindInto(body, fields[:], "model", "stream") == nil {
		model, _ = fields[0].String(body)
		stream = fields[1].Bool(body)
	}

	sel, err := selectProvider(snap, rt.family, r.Header.Get(ProviderHeader), model, dec.PassKey)
	if err != nil {
		writeError(w, rt.family, http.StatusBadRequest, err.Error())
		return
	}
	p := sel.provider
	if !compatible(rt.family, p) {
		writeError(w, rt.family, http.StatusBadRequest, "provider "+p.Name+
			" does not speak the Anthropic Messages API; cross-format translation arrives in v0.2")
		return
	}
	key := dec.PassKey
	keyName := ""
	if dec.Managed != nil {
		keyName = dec.Managed.Name
		if !dec.Managed.Allows(p.Name) {
			writeError(w, rt.family, http.StatusForbidden, "key "+keyName+" may not use provider "+p.Name)
			return
		}
		if !p.HasServerKey() {
			writeError(w, rt.family, http.StatusServiceUnavailable, "provider "+p.Name+
				" has no server-side API key configured")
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
	})
	if res.Status == 0 { // failed before any response byte was written
		writeError(w, rt.family, http.StatusBadGateway, "provider "+p.Name+" is unreachable")
		res.Status = http.StatusBadGateway
	}
	h.observe(Event{
		Route: rt.path, Provider: p.Name, Model: sel.model, Key: keyName, Stream: stream,
		Status: res.Status, Bytes: res.Bytes, TTFB: res.TTFB, Duration: res.Duration, Err: err,
	})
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
