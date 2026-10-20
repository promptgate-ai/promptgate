// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package ui is the embedded web UI: server-rendered html/template pages
// with a little vanilla JS, every asset inside the binary. It runs on its
// own listener (ui.listen) or under a path of the gateway's port
// (ui.mount), never mixed into the API routes.
package ui

import (
	"bytes"
	"log/slog"
	"net/http"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/version"
)

// Options configure the UI.
type Options struct {
	// Mount is the path prefix when the UI shares the gateway's port
	// ("" on its own listener).
	Mount string
	Log   *slog.Logger
}

// UI serves the web pages.
type UI struct {
	opts   Options
	assets *assets
	pages  map[string]*pageTemplate
	h      http.Handler
}

// page is what every template gets.
type page struct {
	Title   string
	Active  string // nav item key
	Nav     []navSection
	Version string
	Flash   []flash
	Data    any
}

type flash struct{ Kind, Text string }

var bufs = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// New builds the UI; templates and assets are checked here, so a broken
// build fails at start rather than on the first request.
func New(opts Options) (*UI, error) {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	a, err := loadAssets()
	if err != nil {
		return nil, err
	}
	u := &UI{opts: opts, assets: a}
	if u.pages, err = u.parsePages(); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static/{file}", a.serve)
	mux.HandleFunc("GET /{$}", u.home)
	mux.HandleFunc("/", u.notFound)
	var h http.Handler = mux
	if opts.Mount != "" {
		h = http.StripPrefix(opts.Mount, h)
	}
	u.h = secure(h)
	return u, nil
}

// ServeHTTP implements http.Handler.
func (u *UI) ServeHTTP(w http.ResponseWriter, r *http.Request) { u.h.ServeHTTP(w, r) }

// render executes a page into a buffer first, so a template error
// becomes a clean 500 instead of half a page.
func (u *UI) render(w http.ResponseWriter, status int, name string, p page) {
	t, ok := u.pages[name]
	if !ok {
		u.opts.Log.Error("ui: unknown page", "page", name)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.Nav, p.Version = nav, version.Version
	buf := bufs.Get().(*bytes.Buffer)
	defer func() { buf.Reset(); bufs.Put(buf) }()
	if err := t.Execute(buf, p); err != nil {
		u.opts.Log.Error("ui: render failed", "page", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (u *UI) home(w http.ResponseWriter, _ *http.Request) {
	u.render(w, http.StatusOK, "home", page{Title: "Dashboard", Active: "dashboard"})
}

func (u *UI) notFound(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u.render(w, http.StatusNotFound, "notfound", page{Title: "Not found"})
}
