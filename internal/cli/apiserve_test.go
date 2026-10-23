// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
)

func TestStartServesAPIs(t *testing.T) {
	old := watchInterval
	watchInterval = 20 * time.Millisecond
	t.Cleanup(func() { watchInterval = old })
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.URL.Path+" "+r.Header.Get("Authorization"))
	}))
	t.Cleanup(up.Close)
	plain, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	g := startGatewayEnv(t, map[string]string{"UPSTREAM_TOKEN": "up-secret"}, "keys:\n  - name: ci\n    hash: "+hash+"\napis:\n  echo:\n    url: "+up.URL+"/v3\n    private: true\n"+
		"    headers: { set: { Authorization: \"Bearer ${UPSTREAM_TOKEN}\" } }\n")
	defer func() {
		if err := g.stop(); err != nil {
			t.Errorf("start returned %v", err)
		}
	}()
	if !strings.Contains(g.out.String(), "/api/<api>/… (1 APIs)") {
		t.Errorf("banner lacks the API gateway:\n%s", g.out)
	}
	get := func(path string) (int, string) {
		req, _ := http.NewRequest("GET", "http://"+g.addr+path, nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := get("/api/echo/user/repos"); code != 200 || body != "/v3/user/repos Bearer up-secret" {
		t.Errorf("GET: %d %q", code, body)
	}
	// A reload adds an API without a restart.
	b, _ := os.ReadFile(g.cfgPath)
	if err := os.WriteFile(g.cfgPath, append(b, "  second:\n    url: "+up.URL+"\n    private: true\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { code, _ := get("/api/second/x"); return code == 200 })
}

func TestAPIRequestsInLogAndStats(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	t.Cleanup(up.Close)
	plain, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "keys:\n  - name: ci\n    hash: "+hash+"\napis:\n  echo: { url: "+up.URL+", private: true }\n")
	for _, m := range []string{"GET", "POST", "GET"} {
		req, _ := http.NewRequest(m, "http://"+addr+"/api/echo/items?page=2", nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	stop()
	if code := h.run("logs", "--surface", "api"); code != 0 {
		t.Fatalf("logs: %s", h.err)
	}
	lines := strings.Split(strings.TrimSpace(h.out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "echo") || !strings.Contains(lines[0], "GET") || strings.Contains(h.out.String(), "page=2") {
		t.Errorf("logs:\n%s", h.out)
	}
	if code := h.run("stats", "--by", "method"); code != 0 || !strings.Contains(h.out.String(), "GET") || !strings.Contains(h.out.String(), "POST") {
		t.Errorf("stats --by method:\n%s %s", h.out, h.err)
	}
	if code := h.run("stats"); code != 0 || !strings.Contains(h.out.String(), "No requests") {
		t.Errorf("model stats must not count API calls:\n%s", h.out)
	}
}

func TestOAuthPresetsCommand(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("oauth", "presets"); code != 0 || !strings.Contains(h.out.String(), "zendesk") || strings.Count(h.out.String(), "\n") != 31 {
		t.Errorf("presets:\n%s %s", h.out, h.err)
	}
	if code := h.run("oauth", "presets", "airtable"); code != 0 || !strings.Contains(h.out.String(), "basic") || !strings.Contains(h.out.String(), "S256") {
		t.Errorf("airtable:\n%s", h.out)
	}
	if code := h.run("oauth", "presets", "--json"); code != 0 || !strings.Contains(h.out.String(), `"TokenAuth": "basic"`) {
		t.Errorf("json:\n%.300s", h.out)
	}
	if code := h.run("oauth", "presets", "nope"); code != 1 {
		t.Errorf("unknown preset: exit %d", code)
	}
}

func TestAPIsCommands(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Seen", r.Header.Get("X-Caller"))
		if strings.HasSuffix(r.URL.Path, "/fail") {
			w.WriteHeader(418)
		}
		_, _ = io.WriteString(w, r.Method+" "+r.URL.Path+" "+string(b))
	}))
	t.Cleanup(up.Close)
	h := newHarness(t, nil)
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "apis:\n  echo:\n    url: " + up.URL + "/v1\n    private: true\n    headers: { set: { X-Caller: \"{{ key }}\" } }\n" +
		"  gh: { oauth: gh }\noauth:\n  connections:\n    gh: { preset: github, client_id: x }\n"
	if err := os.WriteFile(h.configPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := h.run("apis", "list"); code != 0 || !strings.Contains(h.out.String(), "/api/echo/…") ||
		!strings.Contains(h.out.String(), "headers (X-Caller)") || !strings.Contains(h.out.String(), "https://api.github.com") ||
		!strings.Contains(h.out.String(), "oauth:gh") {
		t.Errorf("list:\n%s %s", h.out, h.err)
	}
	if code := h.run("apis", "call", "echo", "post", "items", "-d", `{"a":1}`, "-i"); code != 0 ||
		!strings.Contains(h.out.String(), `POST /v1/items {"a":1}`) || !strings.Contains(h.out.String(), "X-Seen: cli") {
		t.Errorf("call:\n%s %s", h.out, h.err)
	}
	if code := h.run("apis", "call", "echo", "GET", "/fail"); code != 1 {
		t.Errorf("a 418 must exit 1: %d", code)
	}
	if code := h.run("apis", "call", "gh", "GET", "/user"); code != 1 || !strings.Contains(h.out.String(), "oauth connect gh") {
		t.Errorf("not connected:\n%s %s", h.out, h.err)
	}
	if code := h.run("apis", "call", "nope", "GET", "/"); code != 1 {
		t.Error("unknown API")
	}
}
