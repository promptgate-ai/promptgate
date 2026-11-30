// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package control is PromptGate as an MCP server: tools that read its
// state — stats, logs, budgets, anomalies, config, endpoints, keys —
// and, for keys with control: write, change it. Every change goes
// through the same checked path as the web UI: the new file is
// validated as the gateway would load it, written with a backup,
// reloaded, and recorded in the audit trail.
package control

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Options connect the tools to the running gateway.
type Options struct {
	Snapshot   func() *snapshot.Snapshot
	ConfigPath string
	// LogPath is the request log; "" when logging.store is off, which
	// leaves the tools that read it out.
	LogPath string
	// Check validates would-be files as the gateway would load them.
	Check func(config.Overlay) error
	// Reload makes the gateway load what a tool wrote.
	Reload func(context.Context) error
	// Audit records a change; nil refuses every write tool — a change
	// nobody can trace isn't made.
	Audit func(context.Context, audit.Entry) error
	Now   func() time.Time
}

// Caller is who calls a tool.
type Caller struct {
	Key string // pg_ key name
	IP  string
	// Via names the way in for the audit trail: "mcp" (default) or
	// "api" (the Management API).
	Via string
}

// actor is the caller as the audit trail names it: mcp:<key>.
func (w Caller) actor() string {
	if w.Via == "" {
		return "mcp:" + w.Key
	}
	return w.Via + ":" + w.Key
}

// Control serves the tools. It is safe for concurrent use.
type Control struct{ o Options }

// New returns the tools.
func New(o Options) *Control {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Control{o: o}
}

// tool is one of PromptGate's own tools.
type tool struct {
	name, desc string
	schema     string // JSON Schema of the arguments
	write      bool
	run        func(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error)
}

// all lists the tools; read.go and write.go add theirs.
var all = map[string]tool{}

func register(t tool) { all[t.name] = t }

// Tools are the definitions a key with write (or only read) access
// sees, by name.
func (c *Control) Tools(write bool) []jsontext.Value {
	names := make([]string, 0, len(all))
	for n, t := range all {
		if (write || !t.write) && c.available(t) == nil {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	out := make([]jsontext.Value, 0, len(names))
	for _, n := range names {
		t := all[n]
		d := map[string]any{"name": n, "description": t.desc, "inputSchema": jsontext.Value(t.schema),
			"annotations": map[string]bool{"readOnlyHint": !t.write, "destructiveHint": t.write, "openWorldHint": false}}
		if out, ok := outputs[n]; ok {
			d["outputSchema"] = jsontext.Value(out)
		}
		def, _ := json.Marshal(d, json.Deterministic(true))
		out = append(out, def)
	}
	return out
}

// errUnknown answers a tool that doesn't exist or isn't allowed.
var errUnknown = errors.New("unknown tool")

// Call runs a tool and returns its result. A tool the caller may not use
// is errUnknown, like one that doesn't exist; a failing tool is an
// isError result with the reason.
func (c *Control) Call(ctx context.Context, who Caller, write bool, name string, args jsontext.Value) (map[string]any, error) {
	t, ok := all[name]
	if !ok || t.write && !write || c.available(t) != nil {
		return nil, errUnknown
	}
	if len(args) == 0 {
		args = jsontext.Value("{}")
	}
	v, err := t.run(ctx, c, who, args)
	if err != nil {
		return map[string]any{"isError": true, "content": text(err.Error())}, nil
	}
	b, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"content": text(string(b))}
	if b[0] == '{' {
		out["structuredContent"] = jsontext.Value(b)
	}
	return out, nil
}

// IsUnknown reports the error of a tool the caller can't use.
func IsUnknown(err error) bool { return errors.Is(err, errUnknown) }

// available tells why a tool can't run here: the log or the audit trail
// it needs is off.
func (c *Control) available(t tool) error {
	switch {
	case t.write && c.o.Audit == nil:
		return errors.New("write tools need the request log for their audit trail (logging.store)")
	case logTools[t.name] && c.o.LogPath == "":
		return errors.New("needs the request log (logging.store)")
	}
	return nil
}

func text(s string) []map[string]string { return []map[string]string{{"type": "text", "text": s}} }

// decode reads a tool's arguments, refusing members it doesn't know so
// a typo isn't silently ignored.
func decode(args jsontext.Value, v any) error {
	if err := json.Unmarshal(args, v, json.RejectUnknownMembers(true), json.MatchCaseInsensitiveNames(true)); err != nil {
		return argError{fmt.Errorf("arguments: %v", err)}
	}
	return nil
}

// since parses a window like "24h" or "7d"; def when empty.
func since(s string, def time.Duration, now time.Time) (time.Time, error) {
	if s == "" {
		return now.Add(-def), nil
	}
	d, err := config.ParseDuration(s)
	if err != nil || d <= 0 {
		return time.Time{}, argError{fmt.Errorf("since: %q is not a duration like 1h or 7d", s)}
	}
	return now.Add(-d.Std()), nil
}

// reader opens the request log for one call.
func (c *Control) reader() (*store.Reader, error) { return store.OpenReader(c.o.LogPath) }

// writer is the checked write path the web UI uses too.
func (c *Control) writer(ctx context.Context) *configedit.Writer {
	w := &configedit.Writer{Now: c.o.Now}
	if c.o.Check != nil {
		w.Check = func(path string, raw []byte) error { return c.o.Check(config.Overlay{filepath.Clean(path): raw}) }
	}
	if c.o.Reload != nil {
		w.Apply = func() error { return c.o.Reload(ctx) }
	}
	return w
}
