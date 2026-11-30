// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/jsonschema"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// env is a config on disk with the tools on top of it.
type env struct {
	t       *testing.T
	dir     string
	cfgPath string
	snap    atomic.Pointer[snapshot.Snapshot]
	c       *Control

	mu     sync.Mutex
	audits []audit.Entry
}

func getenv(string) string { return "" }

func newEnv(t *testing.T, cfg string, events ...event.Event) *env {
	t.Helper()
	e := &env{t: t, dir: t.TempDir()}
	e.cfgPath = filepath.Join(e.dir, "promptgate.yaml")
	if err := os.WriteFile(e.cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	o := Options{Snapshot: e.snap.Load, ConfigPath: e.cfgPath, Reload: e.reload, Check: e.check,
		Audit: func(_ context.Context, a audit.Entry) error {
			e.mu.Lock()
			e.audits = append(e.audits, a)
			e.mu.Unlock()
			return nil
		}}
	if events != nil {
		o.LogPath = filepath.Join(e.dir, "log.db")
		w, err := store.Open(o.LogPath, store.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			w.Observe(ev)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	e.c = New(o)
	return e
}

func (e *env) load(files config.Overlay) (*snapshot.Snapshot, error) {
	cfg, _, err := config.Load(config.Options{Path: e.cfgPath, Explicit: true, Getenv: getenv, Files: files})
	if err != nil {
		return nil, err
	}
	return snapshot.Build(cfg, catalog.Builtin(), getenv)
}

func (e *env) check(files config.Overlay) error { _, err := e.load(files); return err }

func (e *env) reload(context.Context) error {
	s, err := e.load(nil)
	if err == nil {
		e.snap.Store(s)
	}
	return err
}

// call runs a tool with write access and returns the result's text and
// whether it is an error.
func (e *env) call(name, args string) (string, bool) {
	e.t.Helper()
	res, err := e.c.Call(context.Background(), Caller{Key: "admin", IP: "127.0.0.1"}, true, name, jsontext.Value(args))
	if err != nil {
		e.t.Fatalf("%s: %v", name, err)
	}
	b, _ := json.Marshal(res["content"])
	var content []map[string]string
	_ = json.Unmarshal(b, &content)
	isErr, _ := res["isError"].(bool)
	if !isErr { // every answer matches the schema the API and MCP publish
		s, err := jsonschema.Compile([]byte(outputs[name]))
		if err != nil {
			e.t.Fatalf("%s output schema: %v", name, err)
		}
		if err := s.Validate([]byte(content[0]["text"])); err != nil {
			e.t.Errorf("%s answered outside its output schema: %v\n%s", name, err, content[0]["text"])
		}
	}
	return content[0]["text"], isErr
}

func (e *env) file(name string) string {
	e.t.Helper()
	b, _ := os.ReadFile(filepath.Join(e.dir, name))
	return string(b)
}

func logged(provider, model, key string, status int) event.Event {
	return event.Event{Time: time.Now(), Route: "/v1/chat/completions", Provider: provider, Model: model, Key: key,
		Status: status, Duration: 20 * time.Millisecond}
}
