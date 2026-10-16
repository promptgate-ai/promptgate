// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/update"
	"github.com/promptgate-ai/promptgate/internal/version"
)

func manifestServer(t *testing.T, v string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/version.json" {
			http.NotFound(w, r) // signature/checksums missing: download must fail safely
			return
		}
		host := "http://" + r.Host
		_ = json.NewEncoder(w).Encode(update.Manifest{Name: "promptgate", Version: v,
			Checksums: host + "/checksums.txt", Signature: host + "/checksums.txt.sig",
			Platforms: map[string]string{runtime.GOOS + "/" + runtime.GOARCH: host + "/promptgate-bin"}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/version.json"
}

func withVersion(t *testing.T, v string) {
	old := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = old })
}

func TestUpdateCheck(t *testing.T) {
	withVersion(t, "0.1.0")
	h := newHarness(t, map[string]string{EnvUpdateURL: manifestServer(t, "v0.2.0")})
	if code := h.run("update", "--check"); code != 0 || !strings.Contains(h.out.String(), "Update available: 0.1.0 → v0.2.0") {
		t.Errorf("check: %s %s", h.out, h.err)
	}
	h2 := newHarness(t, map[string]string{EnvUpdateURL: manifestServer(t, "v0.1.0")})
	if code := h2.run("update"); code != 0 || !strings.Contains(h2.out.String(), "up to date") {
		t.Errorf("up to date: %s %s", h2.out, h2.err)
	}
}

func TestUpdateRefusesManagedAndUnverifiable(t *testing.T) {
	withVersion(t, "0.1.0")
	h := newHarness(t, map[string]string{EnvUpdateURL: manifestServer(t, "v0.2.0")})
	h.app.Executable = func() (string, error) { return "/opt/homebrew/bin/promptgate", nil }
	if code := h.run("update"); code != 1 || !strings.Contains(h.err.String(), "brew upgrade") {
		t.Errorf("homebrew: %s", h.err)
	}
	exe := filepath.Join(t.TempDir(), "promptgate")
	_ = os.WriteFile(exe, []byte("OLD"), 0o755)
	h.app.Executable = func() (string, error) { return exe, nil }
	if code := h.run("update"); code != 1 {
		t.Error("a release without signature must not install")
	}
	if got, _ := os.ReadFile(exe); string(got) != "OLD" {
		t.Error("binary must be untouched after a failed update")
	}
}

func TestUpdateUnreachable(t *testing.T) {
	h := newHarness(t, map[string]string{EnvUpdateURL: "http://127.0.0.1:1/version.json"})
	if code := h.run("update", "--check"); code != 1 {
		t.Error("unreachable manifest must fail")
	}
	if exe, err := NewApp().executable(); err != nil || exe == "" {
		t.Errorf("real executable: %q %v", exe, err)
	}
}
