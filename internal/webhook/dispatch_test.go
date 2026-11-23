// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package webhook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/store"
)

const secret = "a test secret of at least 24 bytes"

// receiver records what reaches it; fail decides the answer.
type receiver struct {
	srv   *httptest.Server
	mu    sync.Mutex
	got   []string // webhook-id of each request
	types []string // the event type of each
	fail  atomic.Int32
}

func newReceiver(t *testing.T) *receiver {
	rc := &receiver{}
	rc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc.mu.Lock()
		var e ops.Event
		_ = json.NewDecoder(r.Body).Decode(&e)
		rc.got, rc.types = append(rc.got, r.Header.Get(HeaderID)), append(rc.types, e.Type)
		rc.mu.Unlock()
		if rc.fail.Load() != 0 {
			rc.fail.Add(-1)
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	}))
	t.Cleanup(rc.srv.Close)
	return rc
}

func (rc *receiver) ids() []string {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]string(nil), rc.got...)
}

type env struct {
	t     *testing.T
	st    *store.WebhookStore
	bus   *ops.Bus
	cfg   atomic.Pointer[config.Config]
	clock atomic.Int64 // unix ms
	d     *Dispatcher
	stop  func()
}

func newEnv(t *testing.T, path string, hooks map[string]config.Webhook, max int) *env {
	t.Helper()
	if path == "" {
		path = filepath.Join(t.TempDir(), "pg.db")
	}
	st, err := store.OpenWebhooks(path)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: st, bus: ops.New()}
	cfg := config.Default()
	cfg.Webhooks = hooks
	e.cfg.Store(cfg)
	e.clock.Store(time.Now().UnixMilli())
	e.d = New(Options{Store: st, Config: e.cfg.Load, Bus: e.bus, MaxPending: max,
		Now: func() time.Time { return time.UnixMilli(e.clock.Load()) }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.d.Run(ctx); close(done) }()
	e.stop = func() { cancel(); <-done; e.bus.Close(); st.Close() }
	t.Cleanup(func() {
		if e.stop != nil {
			e.stop()
		}
	})
	return e
}

func hook(url string, events ...string) config.Webhook {
	return config.Webhook{URL: url, Secret: secret, Events: events, Private: true, Timeout: config.Duration(2 * time.Second)}
}

// backingOff waits until the failed attempt is recorded and the next
// one scheduled.
func (e *env) backingOff() {
	e.t.Helper()
	waitUntil(e.t, func() bool {
		next, ok, _ := e.st.NextDue(context.Background())
		return ok && next.After(time.UnixMilli(e.clock.Load()))
	})
}

// advance moves the clock and wakes the dispatcher.
func (e *env) advance(d time.Duration) {
	e.clock.Add(d.Milliseconds())
	select {
	case e.d.wake <- struct{}{}:
	default:
	}
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("condition not met")
}

func TestDeliversInOrder(t *testing.T) {
	rc := newReceiver(t)
	e := newEnv(t, "", map[string]config.Webhook{"ops": hook(rc.srv.URL, "budget.*")}, 0)
	e.bus.Publish(ops.BudgetWarning, map[string]any{"n": 1})
	e.bus.Publish(ops.MCPServerDown, nil) // not wanted
	e.bus.Publish(ops.BudgetExceeded, map[string]any{"n": 2})
	waitUntil(t, func() bool { return len(rc.ids()) == 2 })
	waitUntil(t, func() bool { _, ok, _ := e.st.NextDue(context.Background()); return !ok }) // both recorded delivered
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.types[0] != ops.BudgetWarning || rc.types[1] != ops.BudgetExceeded {
		t.Fatalf("out of order: %v", rc.types)
	}
}

func TestRetriesKeepTheID(t *testing.T) {
	rc := newReceiver(t)
	rc.fail.Store(2)
	e := newEnv(t, "", map[string]config.Webhook{"ops": hook(rc.srv.URL, "*")}, 0)
	e.bus.Publish(ops.LogDropped, nil)
	waitUntil(t, func() bool { return len(rc.ids()) == 1 })
	e.backingOff()
	e.advance(40 * time.Second) // past the first backoff
	waitUntil(t, func() bool { return len(rc.ids()) == 2 })
	e.backingOff()
	e.advance(3 * time.Minute)
	waitUntil(t, func() bool { return len(rc.ids()) == 3 })
	ids := rc.ids()
	if ids[0] != ids[1] || ids[1] != ids[2] {
		t.Fatalf("webhook-id changed between attempts: %v", ids)
	}
	waitUntil(t, func() bool { _, ok, _ := e.st.NextDue(context.Background()); return !ok })
}

// A receiver that is down holds up only its own deliveries.
func TestHooksAreIndependent(t *testing.T) {
	up, down := newReceiver(t), newReceiver(t)
	down.fail.Store(1000)
	e := newEnv(t, "", map[string]config.Webhook{"up": hook(up.srv.URL, "*"), "down": hook(down.srv.URL, "*")}, 0)
	for range 3 {
		e.bus.Publish(ops.LimitExceeded, nil)
	}
	waitUntil(t, func() bool { return len(up.ids()) == 3 })
	if n := len(down.ids()); n != 1 {
		t.Fatalf("the down receiver got %d attempts: the later events must wait for the first", n)
	}
}

// Deliveries survive a restart and go out once the receiver is back.
func TestQueueSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pg.db")
	rc := newReceiver(t)
	url := rc.srv.URL
	rc.srv.Close() // offline
	e := newEnv(t, path, map[string]config.Webhook{"ops": hook(url, "*")}, 0)
	e.bus.Publish(ops.OAuthReconnect, map[string]any{"connection": "github"})
	e.backingOff()
	e.stop()
	e.stop = nil

	back := newReceiver(t)
	cfgHook := hook(back.srv.URL, "*")
	e2 := newEnv(t, path, map[string]config.Webhook{"ops": cfgHook}, 0)
	e2.advance(time.Minute)
	waitUntil(t, func() bool { return len(back.ids()) == 1 })
}

func TestQueueCap(t *testing.T) {
	rc := newReceiver(t)
	rc.fail.Store(1000)
	e := newEnv(t, "", map[string]config.Webhook{"ops": hook(rc.srv.URL, "*")}, 2)
	for range 5 {
		e.bus.Publish(ops.LimitExceeded, nil)
	}
	waitUntil(t, func() bool { return e.d.Dropped()["ops"] == 3 })
}

func TestRemovedHookIsGivenUp(t *testing.T) {
	rc := newReceiver(t)
	rc.fail.Store(1000)
	e := newEnv(t, "", map[string]config.Webhook{"ops": hook(rc.srv.URL, "*")}, 0)
	e.bus.Publish(ops.LimitExceeded, nil)
	waitUntil(t, func() bool { return len(rc.ids()) == 1 })
	e.backingOff()
	cfg := config.Default()
	e.cfg.Store(cfg) // removed by a reload
	e.advance(2 * time.Hour)
	waitUntil(t, func() bool { _, ok, _ := e.st.NextDue(context.Background()); return !ok })
}
