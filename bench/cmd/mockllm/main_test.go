// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	addr, opts, err := parse([]string{"-addr", ":1", "-chunks", "7", "-ttft", "5ms"})
	if err != nil {
		t.Fatal(err)
	}
	if addr != ":1" || opts.Chunks != 7 || opts.FirstTokenDelay != 5*time.Millisecond {
		t.Errorf("parsed %q %+v", addr, opts)
	}
	if _, _, err := parse([]string{"-chunks", "x"}); err == nil {
		t.Error("expected error for bad flag value")
	}
}

func TestServeAndShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	_, opts, _ := parse(nil)
	go func() { done <- serve(ctx, ln, opts) }()

	res, err := http.Get("http://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Errorf("healthz = %d", res.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
}
