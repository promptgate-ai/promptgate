// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package admin is the Management API: PromptGate's own state over
// plain HTTP and JSON at <surfaces.management.mount>/v1, for scripts,
// CI and dashboards. It serves the same tools as the MCP control plane
// — one implementation, one access rule: a pg_ key with control: read
// (or write).
package admin

import (
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"strings"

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
type Handler struct{ o Options }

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
	resource, ok := route(r.URL.Path, snap.Config.Surfaces.Management.Mount)
	if !ok {
		fail(w, http.StatusNotFound, "not_found", "no such resource — GET "+snap.Config.Surfaces.Management.Mount+"/"+Version+" lists them")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed", r.Method+" is not supported here")
		return
	}
	if resource == "" {
		write(w, http.StatusOK, index(snap.Config.Surfaces.Management.Mount))
		return
	}
	who := control.Caller{Key: key.Name, IP: clientip.From(r, snap.TrustedProxies).String()}
	v, err := h.o.Control.Read(r.Context(), who, strings.ReplaceAll(resource, "-", "_"), r.URL.Query())
	switch {
	case control.IsUnknown(err):
		fail(w, http.StatusNotFound, "not_found", "no resource "+resource)
	case errors.Is(err, control.ErrArgs):
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, control.ErrUnavailable):
		fail(w, http.StatusConflict, "unavailable", err.Error())
	case err != nil:
		h.o.Log.Error("management API", "resource", resource, "err", err)
		fail(w, http.StatusInternalServerError, "internal", "the gateway couldn't answer: "+err.Error())
	default:
		write(w, http.StatusOK, v)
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

// index lists the resources with their paths.
func index(mount string) map[string]any {
	var res []map[string]string
	for _, name := range control.ReadTools() {
		p := strings.ReplaceAll(name, "_", "-")
		res = append(res, map[string]string{"name": p, "path": mount + "/" + Version + "/" + p})
	}
	return map[string]any{"version": Version, "resources": res}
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
