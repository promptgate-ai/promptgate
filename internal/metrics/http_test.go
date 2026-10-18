// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testLogger(w io.Writer) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }

func get(h http.Handler, method, path, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandler(t *testing.T) {
	c := newCollector(t, Options{})
	open := c.Handler("/metrics", "")
	rec := get(open, "GET", "/metrics", "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != ContentType ||
		!strings.Contains(rec.Body.String(), "# TYPE go_goroutines gauge") ||
		!strings.Contains(rec.Body.String(), "go_memstats_heap_alloc_bytes ") {
		t.Errorf("%d %s\n%s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := get(open, "GET", "/other", ""); rec.Code != 404 {
		t.Errorf("other path: %d", rec.Code)
	}
	if rec := get(open, "POST", "/metrics", ""); rec.Code != 405 {
		t.Errorf("POST: %d", rec.Code)
	}
	guarded := c.Handler("/m", "tok")
	for auth, want := range map[string]int{"": 401, "Bearer nope": 401, "Basic tok": 401, "Bearer tok": 200} {
		rec := get(guarded, "GET", "/m", auth)
		if rec.Code != want {
			t.Errorf("auth %q: %d, want %d", auth, rec.Code, want)
		}
		if want == 401 && rec.Header().Get("WWW-Authenticate") == "" {
			t.Error("401 without WWW-Authenticate")
		}
	}
}

func TestTrack(t *testing.T) {
	c := newCollector(t, Options{})
	inside := make(chan struct{})
	release := make(chan struct{})
	h := c.Track(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(inside)
		<-release
	}))
	go get(h, "GET", "/", "")
	<-inside
	if got := text(t, c); !strings.Contains(got, "promptgate_requests_in_flight 1\n") {
		t.Errorf("in flight:\n%s", got)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for c.inFlight.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := text(t, c); !strings.Contains(got, "promptgate_requests_in_flight 0\n") {
		t.Errorf("after: %s", got)
	}
}

func TestServe(t *testing.T) {
	c := newCollector(t, Options{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, c.Handler("/metrics", ""), testLogger(io.Discard)) }()
	res, err := http.Get("http://" + ln.Addr().String() + "/metrics")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("%v %v", res, err)
	}
	res.Body.Close()
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Serve: %v", err)
	}
	// A listener that is already closed fails Serve at once.
	ln2, _ := net.Listen("tcp", "127.0.0.1:0")
	ln2.Close()
	if err := Serve(context.Background(), ln2, c.Handler("/", ""), testLogger(io.Discard)); err == nil {
		t.Error("closed listener must fail")
	}
}
