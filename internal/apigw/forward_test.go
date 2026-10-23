// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"bufio"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestSSRF(t *testing.T) {
	public := func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.Private = false
		c.APIs["echo"] = a
	}
	h := newHarness(t, public)
	r := h.do("GET", "/api/echo/x", h.full, "")
	if r.status != 502 || r.errType() != errSSRF || !strings.Contains(r.body, "127.0.0.1") || len(h.received()) != 0 {
		t.Fatalf("loopback API: %d %s", r.status, r.body)
	}
	allowed := newHarness(t, public, func(_ *harness, c *config.Config) { c.Security.SSRF.Allow = []string{"127.0.0.1"} })
	if r := allowed.do("GET", "/api/echo/x", allowed.full, ""); r.status != 200 {
		t.Errorf("allowlisted: %d %s", r.status, r.body)
	}
	// A retry never repeats a refused destination.
	retry := newHarness(t, public, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.Retries = 3
		c.APIs["echo"] = a
	})
	start := time.Now()
	if r := retry.do("GET", "/api/echo/x", retry.full, ""); r.errType() != errSSRF || time.Since(start) > 90*time.Millisecond {
		t.Errorf("refused destination retried: %s after %v", r.body, time.Since(start))
	}
}

func TestBodyCaps(t *testing.T) {
	h := newHarness(t, func(h *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.MaxRequestBytes, a.MaxResponseBytes = 10, 20
		c.APIs["echo"] = a
	})
	if r := h.do("POST", "/api/echo/x", h.full, strings.Repeat("a", 11)); r.status != 413 || r.errType() != errTooLarge {
		t.Errorf("known length: %d %s", r.status, r.body)
	}
	// A body of unknown length is cut while it streams.
	req, _ := http.NewRequest("POST", h.url+"/api/echo/x", io.NopCloser(strings.NewReader(strings.Repeat("a", 50))))
	req.Header.Set("Authorization", "Bearer "+h.full)
	// The gateway may answer 413 and close while the body is still
	// being sent; then the client sees the connection end instead.
	if resp, err := http.DefaultTransport.RoundTrip(req); err == nil {
		resp.Body.Close()
		if resp.StatusCode != 413 {
			t.Errorf("chunked: %d", resp.StatusCode)
		}
	}
	for _, s := range h.received() {
		if len(s.body) > 10 {
			t.Errorf("the API received %d bytes", len(s.body))
		}
	}
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("b", 21)) })
	if r := h.do("GET", "/api/echo/x", h.full, ""); r.status != 502 || r.errType() != errResponseSize {
		t.Errorf("known response length: %d %s", r.status, r.body)
	}
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		for range 5 {
			_, _ = io.WriteString(w, strings.Repeat("b", 10))
			w.(http.Flusher).Flush()
		}
	})
	if r := h.do("GET", "/api/echo/x", h.full, ""); r.err == nil || len(r.body) > 20 {
		t.Errorf("streamed response not cut: %d bytes, %v", len(r.body), r.err)
	}
}

func TestRetries(t *testing.T) {
	retryBackoff = func(int) time.Duration { return time.Millisecond }
	t.Cleanup(func() { retryBackoff = func(n int) time.Duration { return time.Duration(n) * 100 * time.Millisecond } })
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.Retries = 2
		c.APIs["echo"] = a
	})
	var n atomic.Int32
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) < 3 {
			w.WriteHeader(503)
			return
		}
		_, _ = io.WriteString(w, "third")
	})
	r := h.do("PUT", "/api/echo/x", h.full, "payload")
	got := h.received()
	if r.status != 200 || r.body != "third" || len(got) != 3 || got[2].body != "payload" || got[1].body != "payload" {
		t.Fatalf("PUT: %d %q after %d attempts %+v", r.status, r.body, len(got), got)
	}
	n.Store(0)
	h.mu.Lock()
	h.got = nil
	h.mu.Unlock()
	if r := h.do("POST", "/api/echo/x", h.full, "once"); r.status != 503 || len(h.received()) != 1 {
		t.Errorf("POST retried: %d, %d attempts", r.status, len(h.received()))
	}
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) })
	if r := h.do("GET", "/api/echo/x", h.full, ""); r.status != 503 {
		t.Errorf("last attempt's answer passes through: %d", r.status)
	}
}

func TestTimeoutAndUnreachable(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.Timeout = config.Duration(50 * time.Millisecond)
		c.APIs["echo"] = a
		c.APIs["gone"] = api("http://127.0.0.1:1")
	})
	h.setAnswer(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if r := h.do("GET", "/api/echo/x", h.full, ""); r.status != 504 || r.errType() != errTimeout {
		t.Errorf("timeout: %d %s", r.status, r.body)
	}
	if r := h.do("GET", "/api/gone/x", h.full, ""); r.status != 502 || r.errType() != errUpstream {
		t.Errorf("unreachable: %d %s", r.status, r.body)
	}
}

func TestStreamsAsItArrives(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "data: two\n\n")
	})
	req, _ := http.NewRequest("GET", h.url+"/api/echo/events", nil)
	req.Header.Set("Authorization", "Bearer "+h.full)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	close(release)
	if err != nil || line != "data: one\n" {
		t.Fatalf("first event = %q, %v", line, err)
	}
}

func TestHead(t *testing.T) {
	h := newHarness(t)
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Length", "123") })
	r := h.do("HEAD", "/api/echo/x", h.full, "")
	if r.status != 200 || r.header.Get("Content-Length") != "123" || h.received()[0].method != "HEAD" {
		t.Errorf("HEAD: %d %v", r.status, r.header)
	}
}
