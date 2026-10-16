// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"bytes"
	"errors"
	"net/http"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// exchange carries one request through the pipeline.
type exchange struct {
	w      http.ResponseWriter
	r      *http.Request
	rt     route
	snap   *snapshot.Snapshot
	start  time.Time
	ev     event.Event
	dec    auth.Decision
	body   []byte
	fields [2]jsonsniff.Field // model, stream
	sel    selection
	apiKey string // credential sent upstream
}

// rejection is a stage's early answer to the client.
type rejection struct {
	status int
	msg    string
	header map[string]string // e.g. Retry-After
}

func reject(status int, msg string) *rejection { return &rejection{status: status, msg: msg} }

// stage is one pipeline step; it returns nil to continue.
type stage func(h *Handler, x *exchange) *rejection

// authenticate classifies the caller's credential.
func authenticate(_ *Handler, x *exchange) *rejection {
	dec, err := auth.Decide(x.snap.Config.Auth.Mode, auth.Credential(x.r.Header), x.snap.Keys)
	if err != nil {
		return reject(http.StatusUnauthorized, err.Error())
	}
	x.dec = dec
	if dec.Managed != nil {
		x.ev.Key = dec.Managed.Name
	}
	return nil
}

// readBody buffers the request body (sized from Content-Length) and
// sniffs model and stream without decoding the document.
func readBody(_ *Handler, x *exchange) *rejection {
	r, limit := x.r, x.snap.Config.Server.MaxBodyBytes
	if r.Body == nil || r.Method == http.MethodGet {
		return nil
	}
	if r.ContentLength > limit {
		return reject(http.StatusRequestEntityTooLarge, "request body too large")
	}
	size := r.ContentLength
	if size < 0 {
		size = 4 << 10
	}
	buf := bytes.NewBuffer(make([]byte, 0, size+1)) // +1: EOF without regrowth
	if _, err := buf.ReadFrom(http.MaxBytesReader(x.w, r.Body, limit)); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return reject(http.StatusRequestEntityTooLarge, "request body too large")
		}
		return reject(http.StatusBadRequest, "could not read request body")
	}
	x.body = buf.Bytes()
	if len(x.body) > 0 && jsonsniff.FindInto(x.body, x.fields[:], "model", "stream") == nil {
		x.ev.Model, _ = x.fields[0].String(x.body)
		x.ev.Stream = x.fields[1].Bool(x.body)
	}
	return nil
}

// resolve picks alias, provider and upstream model.
func resolve(_ *Handler, x *exchange) *rejection {
	sel, err := selectProvider(x.snap, x.rt.family, x.r.Header.Get(ProviderHeader), x.ev.Model, x.dec.PassKey)
	if err != nil {
		return reject(http.StatusBadRequest, err.Error())
	}
	x.sel = sel
	x.ev.Provider, x.ev.Preset, x.ev.Model = sel.provider.Name, sel.provider.Preset, sel.model
	if !compatible(x.rt.family, sel.provider) {
		return reject(http.StatusBadRequest, "provider "+sel.provider.Name+
			" does not speak the Anthropic Messages API; cross-format translation is not available yet")
	}
	return nil
}

// authorize decides which credential goes upstream.
func authorize(_ *Handler, x *exchange) *rejection {
	p := x.sel.provider
	x.apiKey = x.dec.PassKey
	if m := x.dec.Managed; m != nil {
		if !m.Allows(p.Name) {
			return reject(http.StatusForbidden, "key "+m.Name+" may not use provider "+p.Name)
		}
		if !p.HasServerKey() {
			return reject(http.StatusServiceUnavailable, "provider "+p.Name+" has no server-side API key configured")
		}
		x.apiKey = p.APIKey
	}
	return nil
}

// rewrite applies the routing outcome to the body: the upstream model
// name and, for aliases, their system prompt and default parameters.
func rewrite(_ *Handler, x *exchange) *rejection {
	if !x.sel.rewrite || len(x.body) == 0 {
		return nil
	}
	body, err := applySelection(x.body, x.fields[0], x.sel, x.rt.system)
	if err != nil {
		return reject(http.StatusBadRequest, "request body is not valid JSON: "+err.Error())
	}
	x.body = body
	return nil
}
