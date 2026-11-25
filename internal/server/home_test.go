// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package server

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func get(srv *Server, path, host, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Host = host
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestHomePageForBrowsersOnly(t *testing.T) {
	srv := New(build(t, nil), slog.New(slog.DiscardHandler), nil)
	browser := "text/html,application/xhtml+xml,*/*;q=0.8"

	rec := get(srv, "/", "127.0.0.1:7878", browser)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("browser: %d %v", rec.Code, rec.Header())
	}
	for _, want := range []string{"PromptGate is running", `href="http://127.0.0.1:7879/"`,
		"OPENAI_BASE_URL=http://127.0.0.1:7878/v1", "ANTHROPIC_BASE_URL=http://127.0.0.1:7878", "http://127.0.0.1:7878/mcp"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}

	// SDKs, curl and health checks keep the JSON 404; other paths too.
	for _, c := range []struct{ path, accept string }{{"/", ""}, {"/", "application/json"}, {"/nope", browser}} {
		if rec := get(srv, c.path, "127.0.0.1:7878", c.accept); rec.Code != 404 || !strings.Contains(rec.Body.String(), "promptgate_not_found") {
			t.Errorf("%s (%q) = %d %s", c.path, c.accept, rec.Code, rec.Body)
		}
	}

	// The Host header is the client's: it is escaped, never markup.
	if body := get(srv, "/", `evil"><script>x</script>`, browser).Body.String(); strings.Contains(body, "<script>") {
		t.Error("host header not escaped")
	}
}

func TestHomePageUILink(t *testing.T) {
	off := false
	for _, c := range []struct {
		name   string
		mutate func(*config.Config)
		want   string
	}{
		{"mounted", func(c *config.Config) { c.UI.Mount = "/ui" }, `href="/ui/"`},
		{"every interface", func(c *config.Config) { c.UI.Listen = "0.0.0.0:9000" }, `href="http://gw.example.com:9000/"`},
		{"off", func(c *config.Config) { c.UI.Enabled = &off }, "The web UI is turned off"},
	} {
		srv := New(build(t, c.mutate), slog.New(slog.DiscardHandler), nil)
		if body := get(srv, "/", "gw.example.com:7878", "text/html").Body.String(); !strings.Contains(body, c.want) {
			t.Errorf("%s: page lacks %q", c.name, c.want)
		}
	}
}
