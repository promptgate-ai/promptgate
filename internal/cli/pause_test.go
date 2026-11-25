// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kardianos/service"
)

func TestPauseAndResume(t *testing.T) {
	old := healthWait
	healthWait = 300 * time.Millisecond
	t.Cleanup(func() { healthWait = old })
	f := &fakeManager{status: service.StatusRunning}
	useFake(t, f)

	// A port nothing listens on yet: the gateway is "down" until we serve it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	h := newHarness(t, nil)
	if code := h.run("setup", "--yes", "--no-key", "--listen", addr); code != 0 {
		t.Fatal(h.err.String())
	}
	_ = os.MkdirAll(filepath.Dir(h.claudeSettings()), 0o700)
	_ = os.WriteFile(h.claudeSettings(), []byte(`{"env":{"DEBUG":"1"}}`), 0o600)
	if code := h.run("connect", "claude-code"); code != 0 {
		t.Fatal(h.err.String())
	}

	if code := h.run("pause"); code != 0 || !strings.Contains(h.out.String(), "Claude Code sends its requests directly again") ||
		!strings.Contains(h.out.String(), "service stopped") {
		t.Fatalf("pause: %d %s %s", code, h.out, h.err)
	}
	if got := readFile(t, h.claudeSettings()); strings.Contains(got, "ANTHROPIC_BASE_URL") || !strings.Contains(got, "DEBUG") {
		t.Errorf("after pause:\n%s", got)
	}
	if !slices.Contains(f.calls, "stop") {
		t.Errorf("calls = %v", f.calls)
	}
	// Pausing again forgets nothing.
	f.status = service.StatusStopped
	if code := h.run("pause"); code != 0 || !strings.Contains(h.out.String(), "Nothing to pause") {
		t.Errorf("second pause: %s", h.out)
	}

	// The service starts but nothing answers: the agent stays direct.
	f.calls = nil
	if code := h.run("resume"); code != 0 || !strings.Contains(h.out.String(), "the agents stay direct") {
		t.Fatalf("resume without gateway: %d %s %s", code, h.out, h.err)
	}
	if !slices.Equal(f.calls, []string{"status", "start"}) || strings.Contains(readFile(t, h.claudeSettings()), "ANTHROPIC_BASE_URL") {
		t.Errorf("calls = %v, settings:\n%s", f.calls, readFile(t, h.claudeSettings()))
	}

	// Now the gateway answers: resume reconnects and forgets the pause.
	ln, err = net.Listen("tcp", addr)
	if err != nil {
		t.Skip("port taken meanwhile:", err)
	}
	gw := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	gw.Listener = ln
	gw.Start()
	defer gw.Close()
	f.status = service.StatusRunning
	if code := h.run("resume"); code != 0 || !strings.Contains(h.out.String(), "through PromptGate again") {
		t.Fatalf("resume: %d %s %s", code, h.out, h.err)
	}
	if got := readFile(t, h.claudeSettings()); !strings.Contains(got, `"ANTHROPIC_BASE_URL": "http://`+addr+`"`) {
		t.Errorf("after resume:\n%s", got)
	}
	if st, _ := h.app.readPause(); len(st.Agents) != 0 {
		t.Errorf("pause state kept: %+v", st)
	}
	if code := h.run("resume"); code != 0 || strings.Contains(h.out.String(), "through PromptGate again") {
		t.Errorf("second resume reconnected again: %s", h.out)
	}
}
