// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package server owns the HTTP listener: it mounts the surfaces, holds
// the live config snapshot and shuts down gracefully.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/pipeline"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// Server is the gateway process. It is safe for concurrent use.
type Server struct {
	snap atomic.Pointer[snapshot.Snapshot]
	pool *proxy.Pool
	mux  *http.ServeMux
	h    http.Handler // mux, possibly wrapped
	log  *slog.Logger
	// reloaded run after each Reload, in order; set before Serve.
	reloaded []func(*snapshot.Snapshot)
}

// New builds a Server around an initial snapshot; opts configure the
// LLM pipeline.
func New(initial *snapshot.Snapshot, log *slog.Logger, observe event.Observer, opts ...pipeline.Option) *Server {
	s := &Server{pool: proxy.NewPool(), mux: http.NewServeMux(), log: log}
	s.snap.Store(initial)
	engine := pipeline.New(s.Current, proxy.NewForwarder(s.pool), observe, opts...)
	engine.Register(s.mux, "/", pipeline.AgentProxyRoutes)
	engine.Register(s.mux, initial.Config.Surfaces.AIGateway.Mount, pipeline.GatewayRoutes)
	s.mux.HandleFunc("GET /healthz", s.health)
	s.mux.HandleFunc("GET /{$}", s.home)
	s.mux.HandleFunc("/", notFound)
	s.h = s.mux
	return s
}

// Mount serves h under prefix on the gateway's own port, e.g. the web
// UI on /ui. Call it before Serve.
func (s *Server) Mount(prefix string, h http.Handler) {
	s.mux.Handle(prefix+"/", h)
	s.mux.Handle(prefix, http.RedirectHandler(prefix+"/", http.StatusMovedPermanently))
}

// Route serves h on exactly path (and path/), e.g. the MCP gateway on
// /mcp. Call it before Serve.
func (s *Server) Route(path string, h http.Handler) {
	s.mux.Handle(path, h)
	s.mux.Handle(path+"/{$}", h)
}

// OnReload runs fn with every snapshot Reload swaps in, e.g. to restart
// the MCP servers whose settings changed. Call it before Serve.
func (s *Server) OnReload(fn func(*snapshot.Snapshot)) { s.reloaded = append(s.reloaded, fn) }

// Pool is the gateway's pool of upstream HTTP clients.
func (s *Server) Pool() *proxy.Pool { return s.pool }

// Wrap puts middleware around every route, e.g. request tracking. Call
// it before Serve.
func (s *Server) Wrap(mw func(http.Handler) http.Handler) { s.h = mw(s.h) }

// Current returns the live snapshot.
func (s *Server) Current() *snapshot.Snapshot { return s.snap.Load() }

// Reload swaps in a new snapshot. In-flight requests finish on the old
// one; connection pools are kept. Listener changes need a restart.
func (s *Server) Reload(next *snapshot.Snapshot) {
	prev := s.snap.Swap(next)
	if prev.Config.Server.Listen != next.Config.Server.Listen {
		s.log.Warn("server.listen changed — restart to apply", "old", prev.Config.Server.Listen, "new", next.Config.Server.Listen)
	}
	if prev.Config.Sessions != next.Config.Sessions || prev.Config.Cache != next.Config.Cache {
		s.log.Warn("sessions.max or cache.max_bytes changed — restart to apply")
	}
	if prev.Config.Surfaces != next.Config.Surfaces {
		s.log.Warn("surfaces changed — restart to apply")
	}
	if !reflect.DeepEqual(prev.Config.UI, next.Config.UI) {
		s.log.Warn("ui settings changed — restart to apply")
	}
	if !reflect.DeepEqual(prev.Config.Metrics, next.Config.Metrics) {
		s.log.Warn("metrics settings changed — restart to apply")
	}
	if prev.Config.Budgets.Timezone != next.Config.Budgets.Timezone {
		s.log.Warn("budgets.timezone changed — restart to apply", "old", prev.Config.Budgets.Timezone, "new", next.Config.Budgets.Timezone)
	}
	for _, fn := range s.reloaded {
		fn(next)
	}
	s.log.Info("config reloaded", "default_provider", next.Providers.Default.Name, "keys", next.Keys.Len())
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler { return s.h }

// Serve accepts connections on ln until ctx is done, then drains
// in-flight requests for up to server.shutdown_timeout.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	cfg := s.Current().Config.Server
	srv := &http.Server{
		Handler:           s.h,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout.Std(),
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
		// No WriteTimeout: streamed responses may legitimately run long;
		// each upstream call is bounded by its provider timeout instead.
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.Std())
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	s.pool.Close()
	if serveErr := <-errc; !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return err
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	snap := s.Current()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status": "ok", "version": version.Version, "default_provider": snap.Providers.Default.Name,
	})
}

func notFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{
		"message": "PromptGate has no route for " + r.Method + " " + r.URL.Path,
		"type":    "invalid_request_error", "code": "promptgate_not_found",
	}})
}
