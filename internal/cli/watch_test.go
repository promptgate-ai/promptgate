// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
)

func TestWatchFilesTriggersOnChange(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	if err := os.WriteFile(a, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trigger := make(chan struct{}, 1)
	go watchFiles(ctx, &watchSet{base: []string{a, b}}, stamps([]string{a, b}), 10*time.Millisecond, trigger)

	time.Sleep(30 * time.Millisecond)
	select {
	case <-trigger:
		t.Fatal("no change, no trigger")
	default:
	}
	if err := os.WriteFile(b, []byte("new file"), 0o600); err != nil { // creation counts
		t.Fatal(err)
	}
	select {
	case <-trigger:
	case <-time.After(2 * time.Second):
		t.Fatal("creating a watched file must trigger")
	}
	if err := os.Remove(a); err != nil { // deletion counts
		t.Fatal(err)
	}
	select {
	case <-trigger:
	case <-time.After(2 * time.Second):
		t.Fatal("removing a watched file must trigger")
	}
}

func TestForwardSignals(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 2)
	trigger := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() { forwardSignals(ctx, sigs, trigger); close(done) }()
	sigs <- os.Interrupt
	sigs <- os.Interrupt // coalesced while a reload is pending
	select {
	case <-trigger:
	case <-time.After(2 * time.Second):
		t.Fatal("signal not forwarded")
	}
	cancel()
	<-done
}

// TestNewKeyWorksWithoutRestart: a key created while the gateway runs is
// accepted once the watcher has picked up keys.yaml.
func TestNewKeyWorksWithoutRestart(t *testing.T) {
	old := watchInterval
	watchInterval = 20 * time.Millisecond
	t.Cleanup(func() { watchInterval = old })

	mock := httptest.NewServer(mockllm.New(mockllm.DefaultOptions()))
	defer mock.Close()
	h := newHarness(t, nil)
	out := &syncBuffer{}
	h.app.Out, h.app.Err = out, &syncBuffer{}
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "server:\n  listen: 127.0.0.1:0\nproviders:\n  openai:\n    base_url: " + mock.URL + "/v1\n    api_key: sk-server\n"
	if err := os.WriteFile(h.configPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = h.app.serve(ctx) }()
	var addr string
	waitFor(t, func() bool {
		m := addrRe.FindStringSubmatch(out.String())
		if m != nil {
			addr = m[1]
		}
		return addr != ""
	})

	call := func(key string) int {
		req, _ := http.NewRequest("POST", "http://"+addr+"/v1/chat/completions", strings.NewReader(`{"model":"mock-1"}`))
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}

	cli := newHarness(t, nil)
	cli.home = h.home
	cli.app.Paths = h.app.Paths
	if code := cli.run("keys", "create", "late"); code != 0 {
		t.Fatal(cli.err.String())
	}
	plain := keyRe.FindString(cli.out.String())
	waitFor(t, func() bool { return call(plain) == 200 })
	cli.run("keys", "revoke", "late")
	waitFor(t, func() bool { return call(plain) == 401 })
}

func TestStampDirSeesFileChanges(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	empty := stampOf(dir)
	if !empty.exists {
		t.Fatal("a directory exists")
	}
	write("a.yaml", "model: x")
	one := stampOf(dir)
	if one == empty {
		t.Error("a new file must change the stamp")
	}
	write("a.yaml", "model: longer")
	if stampOf(dir) == one {
		t.Error("an edited file must change the stamp")
	}
	if stampOf(filepath.Join(dir, "missing")).exists {
		t.Error("a missing directory does not exist")
	}
}
