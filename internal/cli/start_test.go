// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// syncBuffer is safe for the concurrent writes of a running server.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

var addrRe = regexp.MustCompile(`listening on http://(\S+)`)

func TestStartServesAndStops(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra string   // appended to the config file
		args  []string // extra CLI args
		lines bool     // request lines expected
	}{
		{"auto without terminal", "", nil, false},
		{"console on", "logging:\n  console: on\n", nil, true},
		{"quiet beats config", "logging:\n  console: on\n", []string{"--quiet"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) { runStart(t, tc.extra, tc.args, tc.lines) })
	}
}

// runningGateway is a `promptgate start` running in the background.
type runningGateway struct {
	addr      string
	cfgPath   string
	out, errs *syncBuffer
	stop      func() error // cancels start and waits for it
}

func startGateway(t *testing.T, extra string, args ...string) *runningGateway {
	t.Helper()
	return startGatewayEnv(t, nil, extra, args...)
}

// startGatewayUI starts the gateway with its web UI on a free port.
func startGatewayUI(t *testing.T, extra string, args ...string) *runningGateway {
	t.Helper()
	return startGatewayEnv(t, map[string]string{config.EnvUI: "127.0.0.1:0"}, extra, args...)
}

// startGatewayEnv starts the gateway with env as its environment.
func startGatewayEnv(t *testing.T, env map[string]string, extra string, args ...string) *runningGateway {
	t.Helper()
	mock := httptest.NewServer(mockllm.New(mockllm.DefaultOptions()))
	t.Cleanup(mock.Close)

	h := newHarness(t, env)
	cfgPath := filepath.Join(h.home, "pg.yaml")
	body := "server:\n  listen: 0.0.0.0:0\nproviders:\n  openai:\n    base_url: " + mock.URL + "/v1\n" + extra
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return runGateway(t, h, cfgPath, args...)
}

// runGateway runs start with the config at cfgPath until the test
// stops it; h's output goes to the returned buffers.
func runGateway(t *testing.T, h *harness, cfgPath string, args ...string) *runningGateway {
	t.Helper()
	out, errs := &syncBuffer{}, &syncBuffer{}
	h.app.Out, h.app.Err = out, errs
	root := NewRootCommand(h.app)
	root.SetArgs(append([]string{"start", "--config", cfgPath}, args...))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()

	var addr string
	for i := 0; i < 500 && addr == ""; i++ { // a first start hashes a password: slow under -race
		if m := addrRe.FindStringSubmatch(out.String()); m != nil {
			addr = m[1]
		}
		time.Sleep(20 * time.Millisecond)
	}
	if addr == "" {
		cancel()
		t.Fatalf("no banner; start=%v out=%s err=%s", <-done, out, errs)
	}
	return &runningGateway{addr: addr, cfgPath: cfgPath, out: out, errs: errs, stop: func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("start did not stop")
			return nil
		}
	}}
}

func runStart(t *testing.T, extra string, args []string, wantLines bool) {
	g := startGateway(t, extra, args...)
	addr, out, errs := g.addr, g.out, g.errs
	if !strings.Contains(out.String(), "(all interfaces)") || strings.Contains(out.String(), "[::]") {
		t.Errorf("wildcard listen must print a usable address:\n%s", out)
	}
	req, _ := http.NewRequest("POST", "http://"+addr+"/v1/chat/completions", strings.NewReader(`{"model":"mock-1"}`))
	req.Header.Set("Authorization", "Bearer sk-client")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(b), "chatcmpl-mock") {
		t.Errorf("proxied call: %d %s", res.StatusCode, b)
	}
	if !strings.Contains(errs.String(), "listening beyond localhost") {
		t.Errorf("missing exposure warning: %s", errs)
	}
	if err := g.stop(); err != nil {
		t.Errorf("start returned %v", err)
	}
	// The printer is flushed when start returns.
	hasLine := strings.Contains(out.String(), "openai     mock-1")
	if hasLine != wantLines {
		t.Errorf("request line present=%v, want %v:\n%s", hasLine, wantLines, out)
	}
}

func TestConsoleMode(t *testing.T) {
	h := newHarness(t, map[string]string{"NO_COLOR": "1"})
	if live, _ := h.app.consoleMode("auto"); live {
		t.Error("auto must stay quiet without a terminal")
	}
	if live, color := h.app.consoleMode("on"); !live || color {
		t.Error("on prints, without colour when not a terminal")
	}
	if live, _ := h.app.consoleMode("off"); live {
		t.Error("off never prints")
	}
	f, _ := os.CreateTemp(t.TempDir(), "out")
	defer f.Close()
	h.app.Out = f
	if live, _ := h.app.consoleMode("auto"); live {
		t.Error("a regular file is not a terminal")
	}
}

func TestStartFailsOnBadConfigOrPort(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("start", "--provider", "nope"); code != 1 {
		t.Error("unknown provider must fail before listening")
	}
	if code := h.run("start", "--listen", "256.0.0.1:1"); code != 1 {
		t.Error("unusable listen address must fail")
	}
}

func TestWatchReload(t *testing.T) {
	h := newHarness(t, nil)
	l, err := h.app.load()
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := snapshot.Build(l.cfg, h.app.Catalog, h.app.Getenv)
	logs := &syncBuffer{}
	srv := server.New(snap, slog.New(slog.NewTextHandler(logs, nil)), nil)
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		// ch is SIGHUP's channel: it reloads even with no file changed.
		h.app.watchReload(ctx, srv, slog.New(slog.NewTextHandler(logs, nil)), nil, ch, nil, &watchSet{}, nil)
		close(done)
	}()

	h.app.flags.Provider = "groq"
	ch <- struct{}{}
	waitFor(t, func() bool { return srv.Current().Providers.Default.Name == "groq" })

	h.app.flags.Provider = "nope"
	ch <- struct{}{}
	waitFor(t, func() bool { return strings.Contains(logs.String(), "reload failed") })
	if srv.Current().Providers.Default.Name != "groq" {
		t.Error("a broken reload must keep the running config")
	}
	cancel()
	<-done
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	// Generous: slow CI runners (Windows) take a while to flush the log.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func TestIsLoopback(t *testing.T) {
	for host, want := range map[string]bool{"127.0.0.1": true, "::1": true, "localhost": true, "0.0.0.0": false, "": false, "10.0.0.1": false} {
		if isLoopback(host) != want {
			t.Errorf("isLoopback(%q) != %v", host, want)
		}
	}
	if len(reloadSignals()) == 0 && os.PathSeparator == '/' {
		t.Error("Unix builds must reload on SIGHUP")
	}
}

func TestRequestedReloadSkipsItsOwnFileChange(t *testing.T) {
	h := newHarness(t, nil)
	cfg := filepath.Join(h.home, "pg.yaml")
	writeAtomic(t, cfg, "default_provider: openai\n")
	h.app.configPath = cfg
	l, _ := h.app.load()
	snap, _ := snapshot.Build(l.cfg, h.app.Catalog, h.app.Getenv)
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	srv := server.New(snap, log, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trigger, reqs := make(chan struct{}, 1), make(chan chan error)
	go h.app.watchReload(ctx, srv, log, trigger, nil, reqs, &watchSet{base: []string{cfg}}, nil)

	writeAtomic(t, cfg, "default_provider: groq\n")
	if err := reloadNow(ctx, reqs); err != nil || srv.Current().Providers.Default.Name != "groq" {
		t.Fatalf("requested reload: %v", err)
	}
	trigger <- struct{}{} // the watcher noticing the same write
	writeAtomic(t, cfg, "default_provider: anthropic\n")
	trigger <- struct{}{} // a later change: reloads
	waitFor(t, func() bool { return strings.Count(logs.String(), "config reloaded") == 2 })
	// The watcher may also notice a save before the UI's request comes:
	// the request then finds the files loaded already.
	writeAtomic(t, cfg, "default_provider: groq\n")
	trigger <- struct{}{}
	if err := reloadNow(ctx, reqs); err != nil || srv.Current().Providers.Default.Name != "groq" {
		t.Fatalf("requested after the watcher: %v", err)
	}
	if n := strings.Count(logs.String(), "config reloaded"); n != 3 {
		t.Fatalf("one save, %d reloads in all (want 3)", n)
	}

	writeAtomic(t, cfg, "default_provider: nope\n")
	if err := reloadNow(ctx, reqs); err == nil {
		t.Error("a broken file must report its error")
	}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if err := reloadNow(cancelled, make(chan chan error)); err == nil {
		t.Error("a cancelled request returns")
	}
}

// writeAtomic replaces a file the way the web UI and configedit do:
// a temporary file renamed over it, so a watcher never reads half of it.
func writeAtomic(t *testing.T, path, content string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}
