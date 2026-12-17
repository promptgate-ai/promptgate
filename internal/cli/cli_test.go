// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/paths"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

type harness struct {
	app      *App
	out, err *bytes.Buffer
	home     string
}

func newHarness(t *testing.T, env map[string]string) *harness {
	t.Helper()
	home := t.TempDir()
	// The web UI is off unless a test asks for it: it would bind its
	// default port, and its first start hashes a password.
	if _, ok := env[config.EnvUI]; !ok {
		env = maps.Clone(env)
		if env == nil {
			env = map[string]string{}
		}
		env[config.EnvUI] = "off"
	}
	getenv := func(k string) string { return env[k] }
	h := &harness{out: &bytes.Buffer{}, err: &bytes.Buffer{}, home: home}
	h.app = &App{
		Out: h.out, Err: h.err, Getenv: getenv, Catalog: catalog.Builtin(),
		Paths: paths.Resolver{GOOS: "linux", Getenv: getenv, Home: func() (string, error) { return home, nil }},
		// Coding agents count as installed only when a test creates
		// their config directory under home.
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
	}
	return h
}

func (h *harness) run(args ...string) int {
	h.out.Reset()
	h.err.Reset()
	return Execute(h.app, args)
}

func (h *harness) configPath() string {
	return filepath.Join(h.home, ".config", "promptgate", "promptgate.yaml")
}

func TestVersion(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("version"); code != 0 || !strings.HasPrefix(h.out.String(), "promptgate ") {
		t.Fatalf("code=%d out=%q", code, h.out)
	}
	if code := h.run("version", "--json"); code != 0 || !json.Valid(h.out.Bytes()) {
		t.Fatalf("json version: code=%d out=%q", code, h.out)
	}
}

func TestSetupWritesLoadableConfig(t *testing.T) {
	h := newHarness(t, map[string]string{"GROQ_API_KEY": "gsk_x"})
	if code := h.run("setup", "--listen", "127.0.0.1:9100"); code != 0 {
		t.Fatalf("setup failed: %s", h.err)
	}
	if !strings.Contains(h.out.String(), "default provider: groq") || !strings.Contains(h.out.String(), "http://127.0.0.1:9100/v1") ||
		!strings.Contains(h.out.String(), "promptgate config set") || !strings.Contains(h.out.String(), configGeneratorURL) {
		t.Errorf("unexpected output: %s", h.out)
	}
	info, err := os.Stat(h.configPath())
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 { // no Unix modes on Windows
		t.Errorf("config perms = %v, want 0600", info.Mode().Perm())
	}
	cfg, src, err := config.Load(config.Options{Path: h.configPath(), Explicit: true, Getenv: h.app.Getenv})
	if err != nil || !src.Loaded || cfg.Server.Listen != "127.0.0.1:9100" || cfg.DefaultProvider != "groq" {
		t.Fatalf("written config does not round-trip: %+v %v", cfg, err)
	}
	if code := h.run("setup"); code != 1 || !strings.Contains(h.err.String(), "already exists") {
		t.Errorf("second setup must refuse: code=%d err=%s", code, h.err)
	}
	if code := h.run("setup", "--force", "--provider", "anthropic"); code != 0 {
		t.Errorf("--force must overwrite: %s", h.err)
	}
}

func TestSetupProviderSelection(t *testing.T) {
	cases := []struct {
		env  map[string]string
		args []string
		want string
	}{
		{nil, nil, "openai"},
		{map[string]string{"OPENAI_API_KEY": "k", "ANTHROPIC_API_KEY": "k"}, nil, "openai"},
		{map[string]string{"ANTHROPIC_API_KEY": "k"}, nil, "anthropic"},
		{map[string]string{"ANTHROPIC_API_KEY": "k"}, []string{"--provider", "mistral"}, "mistral"},
	}
	for _, c := range cases {
		h := newHarness(t, c.env)
		if code := h.run(append([]string{"setup"}, c.args...)...); code != 0 || !strings.Contains(h.out.String(), "default provider: "+c.want) {
			t.Errorf("env=%v args=%v: code=%d out=%s err=%s", c.env, c.args, code, h.out, h.err)
		}
	}
	h := newHarness(t, nil)
	if code := h.run("setup", "--provider", "nope"); code != 1 || !strings.Contains(h.err.String(), "unknown provider") {
		t.Errorf("unknown provider must fail: %s", h.err)
	}
}

func TestInfoTextAndJSON(t *testing.T) {
	h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-proj-x"})
	if code := h.run("info"); code != 0 {
		t.Fatalf("info failed: %s", h.err)
	}
	for _, want := range []string{"built-in defaults", "127.0.0.1:7878", "openai *", "missing ($ANTHROPIC_API_KEY)", "not needed"} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("info missing %q:\n%s", want, h.out)
		}
	}
	if code := h.run("info", "--json", "--provider", "ollama", "--listen", "0.0.0.0:1"); code != 0 {
		t.Fatalf("info --json failed: %s", h.err)
	}
	var r infoReport
	if err := json.Unmarshal(h.out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Provider != "ollama" || r.Listen != "0.0.0.0:1" || r.Loaded || len(r.Providers) != len(h.app.Catalog.Names()) || r.Metrics != "" {
		t.Errorf("report = %+v", r)
	}
	h = newHarness(t, map[string]string{"PROMPTGATE_METRICS_LISTEN": "127.0.0.1:9464"})
	if code := h.run("info"); code != 0 || !strings.Contains(h.out.String(), "http://127.0.0.1:9464/metrics") {
		t.Errorf("info lacks metrics URL: %s", h.out)
	}
}

func TestValidate(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("validate"); code != 0 || !strings.Contains(h.out.String(), "built-in defaults") {
		t.Fatalf("validate defaults: code=%d %s %s", code, h.out, h.err)
	}
	bad := filepath.Join(h.home, "bad.yaml")
	if err := os.WriteFile(bad, []byte("server:\n  listen: nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := h.run("validate", "--config", bad); code != 1 || !strings.Contains(h.err.String(), "server.listen") {
		t.Errorf("bad config: code=%d err=%s", code, h.err)
	}
	if code := h.run("validate", "--config", filepath.Join(h.home, "missing.yaml")); code != 1 {
		t.Error("explicit missing --config must fail")
	}
}

func TestPathErrorsSurface(t *testing.T) {
	h := newHarness(t, nil)
	h.app.Paths.Home = func() (string, error) { return "", errors.New("no home") }
	for _, cmd := range []string{"info", "validate", "setup"} {
		if code := h.run(cmd); code != 1 || !strings.Contains(h.err.String(), "no home") {
			t.Errorf("%s: code=%d err=%s", cmd, code, h.err)
		}
	}
}

func TestEnvConfigOverrideIsExplicit(t *testing.T) {
	h := newHarness(t, map[string]string{paths.EnvConfig: "/does/not/exist.yaml"})
	if code := h.run("info"); code != 1 {
		t.Error("PROMPTGATE_CONFIG pointing at a missing file must fail")
	}
}

func TestNewApp(t *testing.T) {
	if a := NewApp(); a.Out == nil || a.Catalog == nil || a.Getenv == nil {
		t.Fatal("NewApp incomplete")
	}
}

func TestLicenses(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("licenses"); code != 0 || !strings.Contains(h.out.String(), "gitleaks") || !strings.Contains(h.out.String(), "modernc.org/sqlite") {
		t.Errorf("licenses: %d %.200s", code, h.out)
	}
}
