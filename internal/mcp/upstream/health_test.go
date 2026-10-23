// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// transitions records what a Health hook hears.
type transitions struct {
	mu  sync.Mutex
	got []string
}

func (h *transitions) hook(up bool, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if up {
		h.got = append(h.got, "up")
		return
	}
	h.got = append(h.got, fmt.Sprintf("down: %v", err != nil))
}

func (h *transitions) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.got, ", ")
}

func TestHTTPHealth(t *testing.T) {
	f := &fake{era: mcp.EraModern}
	var failing atomic.Bool
	failing.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			http.Error(w, "down for maintenance", http.StatusBadGateway)
			return
		}
		f.ServeHTTP(w, r)
	}))
	defer srv.Close()
	h := &transitions{}
	c := NewHTTP(HTTPOptions{URL: srv.URL, Health: h.hook})
	defer c.Close()
	for range 3 {
		if _, err := c.Info(context.Background()); err == nil {
			t.Fatal("connected to a failing server")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = c.Info(ctx) // a caller that gave up says nothing
	failing.Store(false)
	for range 2 {
		if _, err := c.Info(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.String(); got != "down: true, up" {
		t.Fatalf("transitions = %q", got)
	}
}

func TestHTTPHealthQuietWhenFine(t *testing.T) {
	h := &transitions{}
	c := NewHTTP(HTTPOptions{URL: newFake(t, &fake{era: mcp.EraModern}).URL, Health: h.hook})
	defer c.Close()
	if _, err := c.Info(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.String(); got != "" {
		t.Fatalf("a first connect reported %q", got)
	}
}

func TestStdioHealth(t *testing.T) {
	t.Parallel()
	h := &transitions{}
	s, log := stdioServer(t, "modern", func(o *StdioOptions) { o.Health = h.hook })
	if text(t, stdioCall(t, s, "", "", CallOptions{})) != "ok" || h.String() != "" {
		t.Fatalf("a first start reported %q", h)
	}
	if _, err := s.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(`{"name":"crash"}`), CallOptions{}); !errors.Is(err, ErrExited) {
		t.Fatalf("crash = %v", err)
	}
	waitUntil(t, func() bool { return strings.Contains(log.String(), "mcp server exited") })
	time.Sleep(restartFirst + 100*time.Millisecond)
	if text(t, stdioCall(t, s, "", "", CallOptions{})) != "ok" {
		t.Fatal("no restart")
	}
	if got := h.String(); got != "down: true, up" {
		t.Fatalf("transitions = %q", got)
	}
}

func TestStdioHealthStartFails(t *testing.T) {
	t.Parallel()
	h := &transitions{}
	s, _ := stdioServer(t, "modern", func(o *StdioOptions) {
		o.Command, o.Health = "/nonexistent/promptgate-test-server", h.hook
	})
	_, _ = s.Info(context.Background())
	_, _ = s.Info(context.Background()) // within the backoff: still down, no second event
	if got := h.String(); got != "down: true" {
		t.Fatalf("transitions = %q", got)
	}
}
