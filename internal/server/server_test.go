// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

func build(t *testing.T, mutate func(*config.Config)) *snapshot.Snapshot {
	t.Helper()
	cfg := config.Default()
	if mutate != nil {
		mutate(cfg)
	}
	s, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestHealthAndNotFound(t *testing.T) {
	srv := New(build(t, nil), slog.New(slog.DiscardHandler), nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"default_provider":"openai"`) {
		t.Errorf("health = %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/nope", nil))
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "promptgate_not_found") {
		t.Errorf("404 = %d %s", rec.Code, rec.Body)
	}
}

func TestReloadSwapsSnapshot(t *testing.T) {
	var logs bytes.Buffer
	srv := New(build(t, nil), slog.New(slog.NewTextHandler(&logs, nil)), nil)
	srv.Reload(build(t, func(c *config.Config) { c.DefaultProvider = "groq"; c.Server.Listen = "127.0.0.1:9999" }))
	if srv.Current().Providers.Default.Name != "groq" {
		t.Fatal("reload did not swap")
	}
	if !strings.Contains(logs.String(), "restart to apply") || !strings.Contains(logs.String(), "config reloaded") {
		t.Errorf("logs = %s", logs.String())
	}
	logs.Reset()
	srv.Reload(build(t, func(c *config.Config) {
		c.DefaultProvider, c.Server.Listen, c.Metrics.Listen = "groq", "127.0.0.1:9999", "127.0.0.1:9464"
	}))
	if !strings.Contains(logs.String(), "metrics settings changed") {
		t.Errorf("metrics change not flagged: %s", logs.String())
	}
	logs.Reset()
	srv.Reload(build(t, func(c *config.Config) {
		c.DefaultProvider, c.Server.Listen, c.Metrics.Listen, c.UI.Mount = "groq", "127.0.0.1:9999", "127.0.0.1:9464", "/ui"
	}))
	if !strings.Contains(logs.String(), "ui settings changed") || strings.Contains(logs.String(), "metrics settings changed") {
		t.Errorf("ui change not flagged alone: %s", logs.String())
	}
}

func TestMount(t *testing.T) {
	srv := New(build(t, nil), slog.New(slog.DiscardHandler), nil)
	srv.Mount("/ui", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ui " + r.URL.Path)) }))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/ui/x", nil))
	if rec.Body.String() != "ui /ui/x" {
		t.Errorf("mounted: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/ui", nil))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/ui/" {
		t.Errorf("redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestRouteAndOnReload(t *testing.T) {
	srv := New(build(t, nil), slog.New(slog.DiscardHandler), nil)
	srv.Route("/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("mcp")) }))
	for path, want := range map[string]string{"/mcp": "mcp", "/mcp/": "mcp", "/mcp/x": "promptgate_not_found"} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	var got []string
	srv.OnReload(func(s *snapshot.Snapshot) { got = append(got, s.Providers.Default.Name) })
	srv.Reload(build(t, func(c *config.Config) { c.DefaultProvider = "groq" }))
	if len(got) != 1 || got[0] != "groq" || srv.Pool() == nil {
		t.Errorf("reload hooks saw %v", got)
	}
}

func TestWrap(t *testing.T) {
	srv := New(build(t, nil), slog.New(slog.DiscardHandler), nil)
	srv.Wrap(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Wrapped", "1")
			next.ServeHTTP(w, r)
		})
	})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 || rec.Header().Get("X-Wrapped") != "1" {
		t.Errorf("wrap: %d %v", rec.Code, rec.Header())
	}
}

func TestServeAndGracefulShutdown(t *testing.T) {
	upstreamRelease := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-upstreamRelease
		_, _ = io.WriteString(w, `{"done":true}`)
	}))
	defer up.Close()

	srv := New(build(t, func(c *config.Config) {
		c.Providers = map[string]config.Provider{"openai": {BaseURL: up.URL + "/v1"}}
	}), slog.New(slog.DiscardHandler), nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, ln) }()

	// Start a slow request, then begin shutdown while it is in flight.
	result := make(chan string, 1)
	go func() {
		req, _ := http.NewRequest("POST", "http://"+ln.Addr().String()+"/v1/chat/completions", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer sk-c")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			result <- "error: " + err.Error()
			return
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		result <- string(b)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	time.Sleep(50 * time.Millisecond)
	close(upstreamRelease)

	if got := <-result; got != `{"done":true}` {
		t.Errorf("in-flight request was not drained: %s", got)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestServeReturnsListenerErrors(t *testing.T) {
	srv := New(build(t, nil), slog.New(slog.DiscardHandler), nil)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	ln.Close()
	if err := srv.Serve(context.Background(), ln); err == nil {
		t.Error("closed listener must fail")
	}
}
