// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package audit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func openLog(t *testing.T, o Options) (*Log, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pg.db")
	if o.Box == nil {
		dir := t.TempDir()
		o.Box = func() (*secretbox.Box, error) { return secretbox.Load(dir, func(string) string { return "" }) }
	}
	l, err := Open(path, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l, path
}

// follow runs Follow for the test's duration.
func follow(t *testing.T, l *Log) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Follow(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	time.Sleep(20 * time.Millisecond) // Follow starts after what exists
}

func TestRecordPublishesAndVerifies(t *testing.T) {
	bus := ops.New()
	sub := bus.Subscribe("test", 8, nil)
	l, _ := openLog(t, Options{Events: bus})
	ctx := context.Background()
	follow(t, l)
	if err := l.Record(ctx, Entry{Actor: "ui:admin", Action: "key_rotate", Detail: "ci", IP: "10.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Record(ctx, Entry{Actor: "cli", Action: "config.changed"}); err != nil {
		t.Fatal(err)
	}
	e := <-sub.Events()
	if e.Type != "key.rotated" || e.Data["actor"] != "ui:admin" || e.Data["detail"] != "ci" || e.Data["ip"] != "10.0.0.1" ||
		e.Data["seq"] != int64(1) {
		t.Fatalf("event %+v", e)
	}
	if e := <-sub.Events(); e.Type != "config.changed" || e.Data["detail"] != nil {
		t.Fatalf("second %+v", e)
	}
	c, err := l.Verify(ctx)
	if err != nil || !c.OK() || c.Entries != 2 {
		t.Fatalf("verify %+v %v", c, err)
	}
	rows, _ := l.Page(ctx, store.AuditFilter{Action: "key.*"}, 10)
	if len(rows) != 1 || rows[0].Action != "key.rotated" {
		t.Fatalf("page %+v", rows)
	}
	if acts, _ := l.Actions(ctx); strings.Join(acts, ",") != "config.changed,key.rotated" {
		t.Fatalf("actions %v", acts)
	}
}

func TestNoKey(t *testing.T) {
	var logs bytes.Buffer
	l, _ := openLog(t, Options{Box: func() (*secretbox.Box, error) { return nil, errors.New("key file unreadable") },
		Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err := l.Record(context.Background(), Entry{Actor: "cli", Action: "key.created"}); err == nil {
		t.Fatal("recorded without a key")
	}
	l.Recorder()(context.Background(), Entry{Actor: "cli", Action: "key.created"})
	if !strings.Contains(logs.String(), "audit write failed") {
		t.Fatalf("log: %s", logs.String())
	}
	if _, err := l.Verify(context.Background()); err == nil {
		t.Fatal("verified without a key")
	}
}

func TestAnchorOnlyWhenNeeded(t *testing.T) {
	calls := 0
	dir := t.TempDir()
	l, _ := openLog(t, Options{Box: func() (*secretbox.Box, error) {
		calls++
		return secretbox.Load(dir, func(string) string { return "" })
	}})
	if err := l.Anchor(context.Background()); err != nil || calls != 0 {
		t.Fatalf("an empty trail opened the key: %v %d", err, calls)
	}
}

func TestPrunePublishes(t *testing.T) {
	bus := ops.New()
	l, _ := openLog(t, Options{Events: bus})
	ctx := context.Background()
	_ = l.Record(ctx, Entry{Time: time.Now().Add(-72 * time.Hour), Actor: "cli", Action: "key.created"})
	_ = l.Record(ctx, Entry{Actor: "cli", Action: "key.deleted"})
	sub := bus.Subscribe("test", 4, nil)
	follow(t, l)
	if n, err := l.Prune(ctx, 48*time.Hour); err != nil || n != 1 {
		t.Fatalf("prune %d %v", n, err)
	}
	if e := <-sub.Events(); e.Type != ops.AuditPruned || e.Data["actor"] != "gateway" {
		t.Fatalf("event %+v", e)
	}
	rows, _ := l.Page(ctx, store.AuditFilter{Action: ops.AuditPruned}, 1)
	if len(rows) != 1 || !strings.Contains(rows[0].Detail, "up to #1") {
		t.Fatalf("pruned entry %+v", rows)
	}
	if c, _ := l.Verify(ctx); !c.OK() {
		t.Fatalf("verify %+v", c)
	}
}

// Another process — a promptgate command — writes to the same trail:
// the gateway's Follow publishes its entries too, and nothing from
// before it started.
func TestFollowPublishesOtherWriters(t *testing.T) {
	bus := ops.New()
	sub := bus.Subscribe("test", 8, nil)
	dir := t.TempDir()
	box := func() (*secretbox.Box, error) { return secretbox.Load(dir, func(string) string { return "" }) }
	gw, path := openLog(t, Options{Events: bus, Box: box})
	_ = gw.Record(context.Background(), Entry{Actor: "ui:admin", Action: "auth.login"}) // before: not published
	follow(t, gw)
	cli, err := Open(path, Options{Box: box})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	_ = cli.Record(context.Background(), Entry{Actor: "cli", Action: "key.created", Detail: "ci"})
	select {
	case e := <-sub.Events():
		if e.Type != "key.created" || e.Data["actor"] != "cli" || e.Data["seq"] != int64(2) {
			t.Fatalf("event %+v", e)
		}
	case <-time.After(3 * followEvery):
		t.Fatal("the other writer's entry was not published")
	}
	if len(sub.Events()) != 0 {
		t.Fatal("an entry from before Follow was published")
	}
}
