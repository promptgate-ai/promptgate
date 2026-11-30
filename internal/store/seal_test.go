// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
)

func box(t *testing.T) *secretbox.Box {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	b, err := secretbox.New(key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// secretBody is what must never appear in the database file.
const secretBody = `{"messages":[{"role":"user","content":"quarterly numbers for ACME-7731"}]}`

func withBodies(e event.Event, req, resp string) event.Event {
	e.Extra = &event.Extra{RequestBody: []byte(req), ResponseBody: []byte(resp)}
	return e
}

// TestBodiesAreSealed: with a sealer the database holds no request
// content, the reader with the key gets it back, any other reader gets
// the row without it.
func TestBodiesAreSealed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "promptgate.db")
	key := box(t)
	big := strings.Repeat(`{"role":"tool","content":"PASS ok pkg 0.01s"},`, 5000) // compresses well
	w, err := Open(path, Options{Sealer: key})
	if err != nil {
		t.Fatal(err)
	}
	e := withBodies(ev("openai", "m", 200, time.Millisecond, 1, 1), secretBody, big)
	shared := e.Extra
	w.Observe(e)
	w.Observe(ev("openai", "m", 200, time.Millisecond, 1, 1)) // no bodies: straight to the queue
	if err := w.Close(); err != nil {                         // flushes the sealing goroutines first
		t.Fatal(err)
	}
	if w.Written() != 2 || shared.BodiesSealed || string(shared.RequestBody) != secretBody {
		t.Fatalf("written %d; the shared Extra was changed: %+v", w.Written(), shared.BodiesSealed)
	}
	raw, _ := os.ReadFile(path)
	if wal, err := os.ReadFile(path + "-wal"); err == nil {
		raw = append(raw, wal...)
	}
	if bytes.Contains(raw, []byte("ACME-7731")) || bytes.Contains(raw, []byte("PASS ok pkg")) {
		t.Fatal("request content is readable in the database file")
	}

	r := reader(t, path)
	r.SetSealer(key)
	var id int64 // sealing runs apart from the queue: the plain row may come first
	_ = r.db.QueryRow(`SELECT id FROM requests WHERE request_body IS NOT NULL`).Scan(&id)
	row, req, resp, err := r.Get(context.Background(), id)
	if err != nil || string(req) != secretBody || resp == nil || string(resp) != big || row.Model != "m" {
		t.Fatalf("with the key: %v %q (%d bytes)", err, req, len(resp))
	}
	var size int
	_ = r.db.QueryRow(`SELECT length(response_body) FROM requests WHERE id = ?`, id).Scan(&size)
	if size*10 > len(big) {
		t.Errorf("stored %d bytes of %d: not compressed", size, len(big))
	}

	for name, s := range map[string]Sealer{"no key": nil, "another key": box(t)} {
		r.SetSealer(s)
		row, req, resp, err := r.Get(context.Background(), id)
		if !errors.Is(err, ErrSealed) || req != nil || resp != nil || row.Model != "m" {
			t.Errorf("%s: %v %q %q %+v", name, err, req, resp, row)
		}
	}
}

// TestSealedBodyBoundToItsPlace: a sealed value copied to another
// column doesn't open.
func TestSealedBodyBoundToItsPlace(t *testing.T) {
	key := box(t)
	path := fill(t, Options{Sealer: key}, withBodies(ev("openai", "m", 200, time.Millisecond, 1, 1), secretBody, `{"a":1}`))
	r := reader(t, path)
	r.SetSealer(key)
	db, err := open(path, false) // the reader is read-only
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE requests SET response_body = request_body WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := r.Get(context.Background(), 1); !errors.Is(err, ErrSealed) {
		t.Errorf("moved value opened: %v", err)
	}
}

// TestPlainBodiesStillRead: rows written without a sealer (before
// v0.10) read as they are, with or without a key.
func TestPlainBodiesStillRead(t *testing.T) {
	path := fill(t, Options{}, withBodies(ev("openai", "m", 200, time.Millisecond, 1, 1), `{"q":1}`, `{"a":2}`))
	r := reader(t, path)
	r.SetSealer(box(t))
	if _, req, resp, err := r.Get(context.Background(), 1); err != nil || string(req) != `{"q":1}` || string(resp) != `{"a":2}` {
		t.Errorf("%v %q %q", err, req, resp)
	}
}

func BenchmarkSealBody(b *testing.B) {
	key := make([]byte, 32)
	s, _ := secretbox.New(key)
	body := bytes.Repeat([]byte(`{"role":"user","content":"func main() { fmt.Println(\"hello\") }"},`), 1000) // ~64 KB
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		sealBody(s, body, "request_body", 1)
	}
}

// TestOlderBodiesSealed: a log written without a key is sealed in the
// background once a key is there; no plain text is left in the file.
func TestOlderBodiesSealed(t *testing.T) {
	var events []event.Event
	for range 150 { // more than one batch
		events = append(events, withBodies(ev("openai", "m", 200, time.Millisecond, 1, 1), secretBody, `{"answer":"ACME-7731 ok"}`))
	}
	events = append(events, ev("openai", "m", 200, time.Millisecond, 1, 1))
	path := fill(t, Options{}, events...)
	key := box(t)
	w, err := Open(path, Options{Sealer: key})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.resealed:
	case <-time.After(10 * time.Second):
		t.Fatal("older bodies not sealed in time")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + "-wal"} {
		if raw, err := os.ReadFile(f); err == nil && bytes.Contains(raw, []byte("ACME-7731")) {
			t.Fatalf("%s still holds plain request content", f)
		}
	}
	r := reader(t, path)
	r.SetSealer(key)
	var plain int
	_ = r.db.QueryRow(`SELECT count(*) FROM requests WHERE sealed = 0 AND request_body IS NOT NULL`).Scan(&plain)
	_, req, resp, err := r.Get(context.Background(), 150)
	if plain != 0 || err != nil || string(req) != secretBody || !strings.Contains(string(resp), "ACME-7731") {
		t.Errorf("plain rows %d; row 150: %v %q %q", plain, err, req, resp)
	}
}

// TestPlainRowsByIndex: finding the rows still to seal reads the
// requests_plain index, not the whole log — it runs at every start.
func TestPlainRowsByIndex(t *testing.T) {
	path := fill(t, Options{}, ev("openai", "m", 200, time.Millisecond, 1, 1))
	r := reader(t, path)
	rows, err := r.db.Query(`EXPLAIN QUERY PLAN SELECT id, ts, request_body, response_body FROM requests
		WHERE id > ? AND sealed = 0 AND (request_body IS NOT NULL OR response_body IS NOT NULL)
		ORDER BY id LIMIT ?`, 0, resealRows)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if got := strings.Join(plan, "; "); !strings.Contains(got, "requests_plain") {
		t.Errorf("plan: %s", got)
	}
}
