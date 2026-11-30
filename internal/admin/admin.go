// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package admin is the Management API: PromptGate's own state over
// plain HTTP and JSON at <surfaces.management.mount>/v1, for scripts,
// CI and dashboards. It serves the same tools as the MCP control plane
// — one implementation, one access rule: a pg_ key with control: read
// (or write).
package admin

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// Version is the API's path segment.
const Version = "v1"

// Options connect the API to the running gateway.
type Options struct {
	Snapshot func() *snapshot.Snapshot
	Control  *control.Control
	Log      *slog.Logger
}

// Handler serves the API; mount it on surfaces.management.mount.
type Handler struct {
	o Options
	// acting runs one action at a time, so If-Match's version check and
	// the change it guards can't interleave with another action's.
	acting sync.Mutex
}

// New returns the API.
func New(o Options) *Handler {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Handler{o: o}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	snap := h.o.Snapshot()
	key, ok := snap.Keys.Lookup(credential(r))
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="PromptGate"`)
		fail(w, http.StatusUnauthorized, "unauthorized", "send a PromptGate key (pg_…) with control access as Authorization: Bearer")
		return
	}
	if !key.Control.Reads() {
		fail(w, http.StatusForbidden, "forbidden", "key "+key.Name+" has no control access — set control: read or write on it")
		return
	}
	mount := snap.Config.Surfaces.Management.Mount
	name, ok := route(r.URL.Path, mount)
	if !ok {
		fail(w, http.StatusNotFound, "not_found", "no such resource — GET "+mount+"/"+Version+" lists them")
		return
	}
	who := control.Caller{Key: key.Name, IP: clientip.From(r, snap.TrustedProxies).String(), Via: "api"}
	tool := strings.ReplaceAll(name, "-", "_")
	switch {
	case name == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		write(w, http.StatusOK, index(mount))
	case name == "openapi.json" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		write(w, http.StatusOK, OpenAPI(mount))
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && slices.Contains(control.WriteTools(), tool):
		w.Header().Set("Allow", "POST")
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed", name+" is an action: POST it with a JSON object of arguments")
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		h.etag(w)
		v, err := h.o.Control.Read(r.Context(), who, tool, r.URL.Query())
		h.answer(w, name, v, err)
	case r.Method == http.MethodPost && slices.Contains(control.WriteTools(), tool):
		if !key.Control.Writes() {
			fail(w, http.StatusForbidden, "forbidden", "key "+key.Name+" has control: read — changes need control: write")
			return
		}
		h.act(w, r, who, name, tool)
	case r.Method == http.MethodPost:
		w.Header().Set("Allow", "GET, HEAD")
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed", name+" is read with GET; the actions are listed at GET "+mount+"/"+Version)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed", r.Method+" is not supported here")
	}
}

// maxBody caps an action's JSON arguments.
const maxBody = 1 << 20

// act runs a write tool. If-Match, when sent, must name the current
// version of the files (the ETag of any GET); otherwise someone changed
// them since the caller looked, and nothing is written.
func (h *Handler) act(w http.ResponseWriter, r *http.Request, who control.Caller, name, tool string) {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		fail(w, http.StatusUnsupportedMediaType, "invalid_request", "send the arguments as application/json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "invalid_request", "arguments larger than 1 MB")
		return
	}
	if len(bytes.TrimSpace(body)) > 0 && !jsontext.Value(body).IsValid() {
		fail(w, http.StatusBadRequest, "invalid_request", "the body is not valid JSON")
		return
	}
	h.acting.Lock()
	defer h.acting.Unlock()
	if want := r.Header.Get("If-Match"); want != "" {
		v, err := h.o.Control.Version()
		if err != nil {
			h.answer(w, name, nil, err)
			return
		}
		if strings.Trim(want, `"`) != v && want != "*" {
			w.Header().Set("ETag", `"`+v+`"`)
			fail(w, http.StatusPreconditionFailed, "precondition_failed", "the configuration changed since that version — read it again, then retry")
			return
		}
	}
	v, err := h.o.Control.Act(r.Context(), who, tool, bytes.TrimSpace(body))
	if err == nil || errors.Is(err, control.ErrSaved) {
		h.etag(w)
	}
	h.answer(w, name, v, err)
}

// etag sends the version of the configuration files.
func (h *Handler) etag(w http.ResponseWriter) {
	if v, err := h.o.Control.Version(); err == nil {
		w.Header().Set("ETag", `"`+v+`"`)
	}
}

// answer writes a tool's result, or its error in the API's shape.
func (h *Handler) answer(w http.ResponseWriter, name string, v any, err error) {
	switch {
	case err == nil:
		write(w, http.StatusOK, v)
	case control.IsUnknown(err):
		fail(w, http.StatusNotFound, "not_found", "no resource "+name)
	case errors.Is(err, control.ErrArgs):
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, control.ErrUnavailable):
		fail(w, http.StatusConflict, "unavailable", err.Error())
	case errors.Is(err, control.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, control.ErrConflict):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, control.ErrSaved):
		h.o.Log.Error("management API", "action", name, "err", err)
		fail(w, http.StatusInternalServerError, "saved_with_problem", err.Error())
	default:
		// The tool refused the change: an invalid config, nothing to
		// change, a key revoking itself.
		fail(w, http.StatusUnprocessableEntity, "rejected", err.Error())
	}
}

// route returns the resource of a path under mount/v1; "" is the index.
func route(path, mount string) (string, bool) {
	rest, ok := strings.CutPrefix(path, mount+"/"+Version)
	if !ok {
		return "", false
	}
	rest = strings.Trim(rest, "/")
	if strings.Contains(rest, "/") {
		return "", false
	}
	return rest, true
}

// index lists the resources (GET) and actions (POST) with their paths.
func index(mount string) map[string]any {
	list := func(names []string) []map[string]string {
		var out []map[string]string
		for _, name := range names {
			p := strings.ReplaceAll(name, "_", "-")
			out = append(out, map[string]string{"name": p, "path": mount + "/" + Version + "/" + p})
		}
		return out
	}
	return map[string]any{"version": Version, "resources": list(control.ReadTools()), "actions": list(control.WriteTools()),
		"openapi": mount + "/" + Version + "/openapi.json"}
}

// credential reads a pg_ key; provider keys never open this API.
func credential(r *http.Request) string {
	if c := auth.Credential(r.Header); strings.HasPrefix(c, auth.KeyPrefix) {
		return c
	}
	return ""
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, v, json.Deterministic(true))
}

// fail answers in the API's one error shape:
// {"error":{"type":"…","message":"…"}}.
func fail(w http.ResponseWriter, status int, typ, msg string) {
	write(w, status, map[string]any{"error": map[string]string{"type": typ, "message": msg}})
}
