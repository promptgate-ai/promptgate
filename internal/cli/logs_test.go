// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// gateway starts `serve` against a mock provider and returns its address
// plus a stop function that waits for the request log to be flushed.
func gateway(t *testing.T, h *harness, extra string) (string, func()) {
	t.Helper()
	mock := httptest.NewServer(mockllm.New(mockllm.Options{Chunks: 3}))
	t.Cleanup(mock.Close)
	out := &syncBuffer{}
	h.app.Out, h.app.Err = out, &syncBuffer{}
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "server:\n  listen: 127.0.0.1:0\nproviders:\n  openai:\n    base_url: " + mock.URL + "/v1\n" +
		"  groq:\n    base_url: " + mock.URL + "/v1\n" + extra
	if err := os.WriteFile(h.configPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = h.app.serve(ctx); close(done) }()
	var addr string
	waitFor(t, func() bool {
		if m := addrRe.FindStringSubmatch(out.String()); m != nil {
			addr = m[1]
		}
		return addr != ""
	})
	return addr, func() { cancel(); <-done; h.app.Out, h.app.Err = h.out, h.err }
}

func post(t *testing.T, addr, body string) {
	t.Helper()
	req, _ := http.NewRequest("POST", "http://"+addr+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-client")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
}

func TestRequestLogEndToEnd(t *testing.T) {
	h := newHarness(t, nil)
	// Costs are looked up by the model the provider reports (the mock
	// always answers "mock-1"); groq has no price for it, so the third
	// request stays unpriced.
	addr, stop := gateway(t, h, "pricing:\n  openai/mock-1: {input: 1, output: 2}\n")
	post(t, addr, `{"model":"mock-1"}`)
	post(t, addr, `{"model":"mock-1","stream":true}`)
	post(t, addr, `{"model":"groq:unpriced-model"}`)
	stop()

	if code := h.run("logs"); code != 0 {
		t.Fatalf("logs: %s", h.err)
	}
	lines := strings.Split(strings.TrimSpace(h.out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "mock-1") || !strings.Contains(lines[0], "12→20") {
		t.Fatalf("logs output:\n%s", h.out)
	}
	// 12 input + 20 output tokens at $1 / $2 per million = $0.000052.
	if !strings.Contains(lines[0], "$0.000052") || !strings.Contains(lines[2], "-") {
		t.Errorf("cost column:\n%s", h.out)
	}
	h.run("logs", "--json", "-n", "1")
	var row jsonRow
	if err := json.Unmarshal(h.out.Bytes(), &row); err != nil || row.Model != "unpriced-model" || row.Provider != "groq" || row.CostUSD != nil {
		t.Errorf("json row = %+v (%v)", row, err)
	}

	if code := h.run("stats"); code != 0 || !strings.Contains(h.out.String(), "(+1 unpriced)") {
		t.Errorf("stats:\n%s %s", h.out, h.err)
	}
	h.run("stats", "--by", "provider", "--json")
	var stats []statJSON
	if err := json.Unmarshal(h.out.Bytes(), &stats); err != nil || len(stats) != 2 || stats[0].Group != "openai" || stats[0].Requests != 2 {
		t.Errorf("stats json = %s (%v)", h.out, err)
	}
	if code := h.run("stats", "--by", "colour"); code != 1 {
		t.Error("bad --by must fail")
	}
}

func TestLogsFollow(t *testing.T) {
	old := followInterval
	followInterval = 20 * time.Millisecond
	t.Cleanup(func() { followInterval = old })

	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "")
	post(t, addr, `{"model":"before"}`)
	stop()
	addr, stop = gateway(t, h, "")
	defer stop()

	cli := newHarness(t, nil)
	cli.app.Paths = h.app.Paths
	out := &syncBuffer{}
	cli.app.Out = out
	root := NewRootCommand(cli.app)
	root.SetArgs([]string{"logs", "-f", "-n", "0"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	// logs -f starts after the newest row it sees. On a slow runner a
	// single request can land before that and never show, so keep sending
	// until one does — every later one is new for the follower.
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "after") {
		if time.Now().After(deadline) {
			t.Fatal("no followed request appeared")
		}
		post(t, addr, `{"model":"after"}`)
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "before") {
		t.Errorf("-n 0 -f must only show new requests:\n%s", out)
	}
}

func TestLogErrors(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("logs"); code != 1 || !strings.Contains(h.err.String(), "no request log yet") {
		t.Errorf("missing log: %s", h.err)
	}
	if code := h.run("stats", "--provider", "nope"); code != 1 {
		t.Error("broken config must fail")
	}
	off := newHarness(t, map[string]string{"PROMPTGATE_CONSOLE": "off"})
	if err := os.MkdirAll(filepath.Dir(off.configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(off.configPath(), []byte("logging:\n  store: off\n"), 0o600)
	if code := off.run("logs"); code != 1 || !strings.Contains(off.err.String(), "disabled") {
		t.Errorf("disabled log: %s", off.err)
	}
	if code := off.run("logs", "--status", "teapot"); code != 1 {
		t.Error("invalid status filter must fail")
	}
}

func TestLogPathAndCost(t *testing.T) {
	h := newHarness(t, nil)
	cfg := config.Default()
	for store, want := range map[string]string{
		"default": filepath.Join(h.home, ".local", "share", "promptgate", "promptgate.db"),
		"x.db":    filepath.Join(h.home, ".local", "share", "promptgate", "x.db"),
		"off":     "",
	} {
		cfg.Logging.Store = store
		if got, err := h.app.logPath(cfg); err != nil || filepath.ToSlash(got) != filepath.ToSlash(want) {
			t.Errorf("logPath(%q) = %q, %v; want %q", store, got, err, want)
		}
	}
	abs := filepath.Join(t.TempDir(), "abs.db")
	cfg.Logging.Store = abs
	if got, _ := h.app.logPath(cfg); got != abs {
		t.Errorf("absolute path changed: %s", got)
	}
	if _, ok := costOf(nil, event.Event{}); ok {
		t.Error("no snapshot, no cost")
	}
	hit := event.Event{Status: 200}
	hit.Ext().CacheHit = true
	if c, ok := costOf(nil, hit); !ok || c != 0 {
		t.Error("an answer from the endpoint cache costs nothing — it is priced, at $0")
	}
}

func TestStatsEmptyLog(t *testing.T) {
	h := newHarness(t, nil)
	path, err := h.app.logPath(config.Default())
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Open(path, store.Options{}) // creates an empty log
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	if code := h.run("stats"); code != 0 || !strings.Contains(h.out.String(), "No requests in the last 24h0m0s") {
		t.Errorf("empty log: %s %s", h.out, h.err)
	}
	if code := h.run("logs"); code != 0 || h.out.Len() != 0 {
		t.Errorf("empty logs output: %q", h.out)
	}
}
