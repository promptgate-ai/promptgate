// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package lists

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
)

// listServer serves body with an ETag; status overrides the answer
// while set.
type listServer struct {
	mu       sync.Mutex
	body     string
	status   int
	requests atomic.Int32
	auth     string
	matched  atomic.Int32 // requests answered 304
}

func (ls *listServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ls.requests.Add(1)
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.auth = r.Header.Get("Authorization")
	if ls.status != 0 {
		w.WriteHeader(ls.status)
		return
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(ls.body)))
	if r.Header.Get("If-None-Match") == etag {
		ls.matched.Add(1)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	_, _ = w.Write([]byte(ls.body))
}

func (ls *listServer) set(body string, status int) {
	ls.mu.Lock()
	ls.body, ls.status = body, status
	ls.mu.Unlock()
}

type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) publish(typ string, data map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, typ)
	for _, v := range data {
		if s, ok := v.(string); ok && strings.Contains(s, "s3cret") {
			r.events = append(r.events, "LEAK")
		}
	}
}

func (r *recorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func TestFetchKeepsTheLastGoodCopy(t *testing.T) {
	ls := &listServer{body: "atlas\nnova\n"}
	srv := httptest.NewServer(ls)
	defer srv.Close()
	rec := &recorder{}
	f := &Fetcher{Local: Local{Dir: t.TempDir()}, Publish: rec.publish}
	src, _ := Decode(map[string]any{"url": srv.URL + "/terms?token=s3cret", "headers": map[string]any{"Authorization": "Bearer t"}})
	ctx := context.Background()

	if err := f.Prime(ctx, []Source{src, src}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Local.Entries(src); !slices.Equal(got, []string{"atlas", "nova"}) || ls.auth != "Bearer t" || ls.requests.Load() != 1 {
		t.Fatalf("primed: %v, auth %q, %d requests", got, ls.auth, ls.requests.Load())
	}
	if err := f.Prime(ctx, []Source{src}); err != nil || ls.requests.Load() != 1 {
		t.Errorf("a copy exists: Prime fetched again (%d)", ls.requests.Load())
	}
	if changed, err := f.fetch(ctx, src); changed || err != nil || ls.matched.Load() != 1 {
		t.Errorf("unchanged: %v %v, 304s %d", changed, err, ls.matched.Load())
	}

	ls.set("", http.StatusBadGateway)
	for range 2 {
		if _, err := f.fetch(ctx, src); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("failure: %v", err)
		}
	}
	if got, _ := f.Local.Entries(src); len(got) != 2 {
		t.Errorf("a failure dropped the copy: %v", got)
	}
	if m, _ := f.Local.Status(src); m.Error == "" || m.Entries != 2 || strings.Contains(m.URL, "s3cret") {
		t.Errorf("meta after failure: %+v", m)
	}

	ls.set("[broken", 0)
	src.Format = FormatJSON
	if _, err := f.fetch(ctx, src); err == nil {
		t.Error("an unparsable list replaced the copy")
	}
	src.Format = FormatLines
	ls.set("atlas\nnova\nzeta\n", 0)
	if changed, err := f.fetch(ctx, src); !changed || err != nil {
		t.Errorf("changed: %v %v", changed, err)
	}
	// The 502s and the broken list are one run of failures: one event.
	want := []string{ops.ListUpdated, ops.ListFailed, ops.ListUpdated}
	if got := rec.list(); !slices.Equal(got, want) {
		t.Errorf("events %v, want %v (one failure event per run of failures, none leaking the token)", got, want)
	}
}

func TestPrimeFailsOnlyRequired(t *testing.T) {
	ls := &listServer{status: http.StatusNotFound}
	srv := httptest.NewServer(ls)
	defer srv.Close()
	f := &Fetcher{Local: Local{Dir: t.TempDir()}}
	optional, _ := Decode(map[string]any{"url": srv.URL + "/a"})
	if err := f.Prime(context.Background(), []Source{optional}); err != nil {
		t.Errorf("optional: %v", err)
	}
	required, _ := Decode(map[string]any{"url": srv.URL + "/b", "required": true})
	if err := f.Prime(context.Background(), []Source{required}); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("required: %v", err)
	}
}

func TestFetchRefusesHugeLists(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := []byte(strings.Repeat("x", 1<<20))
		for range MaxBytes>>20 + 1 {
			_, _ = w.Write(chunk)
		}
	}))
	defer srv.Close()
	f := &Fetcher{Local: Local{Dir: t.TempDir()}}
	src, _ := Decode(map[string]any{"url": srv.URL})
	if _, err := f.fetch(context.Background(), src); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("huge list: %v", err)
	}
}

func TestSyncPollsAndReloads(t *testing.T) {
	ls := &listServer{body: "a\n"}
	srv := httptest.NewServer(ls)
	defer srv.Close()
	changes := make(chan struct{}, 8)
	f := &Fetcher{Local: Local{Dir: t.TempDir()}, OnChange: func() { changes <- struct{}{} }}
	src, _ := Decode(map[string]any{"url": srv.URL})
	src.Refresh = config.Duration(20 * time.Millisecond) // below MinRefresh: tests only
	if err := f.Prime(context.Background(), []Source{src}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.Sync(ctx, []Source{src})
	ls.set("a\nb\n", 0)
	select {
	case <-changes:
	case <-time.After(5 * time.Second):
		t.Fatal("no reload after the list changed")
	}
	if got, _ := f.Local.Entries(src); len(got) != 2 {
		t.Errorf("copy: %v", got)
	}
	f.Sync(ctx, nil) // removed from the config: the poller stops
	n := ls.requests.Load()
	time.Sleep(100 * time.Millisecond)
	if ls.requests.Load() > n+1 {
		t.Errorf("still polling a removed list: %d → %d", n, ls.requests.Load())
	}
	cancel()
	f.Wait()
}

func TestFetchStaysOnTheListsHost(t *testing.T) {
	var leaked atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("X-Api-Key"))
		_, _ = w.Write([]byte("a\n"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/list", http.StatusFound) // same host: followed
			return
		}
		if r.URL.Path == "/list" {
			_, _ = w.Write([]byte("a\nb\n"))
			return
		}
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer srv.Close()
	f := &Fetcher{Local: Local{Dir: t.TempDir()}}
	same, _ := Decode(map[string]any{"url": srv.URL + "/moved"})
	if n, err := f.Try(context.Background(), same); n != 2 || err != nil {
		t.Errorf("same-host redirect: %d %v", n, err)
	}
	away, _ := Decode(map[string]any{"url": srv.URL + "/away", "headers": map[string]any{"X-Api-Key": "k"}})
	if _, err := f.Try(context.Background(), away); err == nil || !strings.Contains(err.Error(), "another host") || leaked.Load() != nil {
		t.Errorf("cross-host redirect: %v, key sent: %v", err, leaked.Load())
	}
}
