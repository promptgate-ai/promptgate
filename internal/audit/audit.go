// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package audit is the one way changes are recorded: the web UI, the
// command line and the MCP control plane all write through a Log. Each
// entry is signed into a hash chain (HMAC-SHA256 with a key derived from
// PromptGate's secret key), so someone with the database but not the key
// can't edit, delete or reorder entries unnoticed, and each is published
// as an operational event under its action.
package audit

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// keyPurpose names the chain's key among those derived from the secret.
const keyPurpose = "promptgate audit chain v1"

// Entry is one change to record.
type Entry struct {
	Time time.Time // zero: now
	// Actor is who made it: "ui:<user>", "cli", "mcp:<key>", "gateway".
	Actor string
	// Action is the catalogue's name (key.created); older names
	// (key_create) are accepted and translated.
	Action string
	Detail string
	IP     string
}

// Options configure a Log.
type Options struct {
	// Box returns the secret key's box, opened on first use; required
	// for writing and verifying.
	Box    func() (*secretbox.Box, error)
	Events *ops.Bus // may be nil
	Log    *slog.Logger
}

// Log records and reads the audit trail. It is safe for concurrent use.
type Log struct {
	st   *store.AuditStore
	o    Options
	poke chan struct{} // a write happened: Follow looks at once
	once sync.Once
	key  []byte
	err  error
}

// Open opens the trail in the request log database at path.
func Open(path string, o Options) (*Log, error) {
	st, err := store.OpenAudit(path)
	if err != nil {
		return nil, err
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Log{st: st, o: o, poke: make(chan struct{}, 1)}, nil
}

// Close releases the database.
func (l *Log) Close() error { return l.st.Close() }

func (l *Log) signingKey() ([]byte, error) {
	l.once.Do(func() {
		box, err := l.o.Box()
		if err != nil {
			l.err = err
			return
		}
		l.key = box.Derive(keyPurpose)
	})
	return l.key, l.err
}

// Record signs e into the chain and publishes it.
func (l *Log) Record(ctx context.Context, e Entry) error {
	key, err := l.signingKey()
	if err != nil {
		return err
	}
	if len(e.Actor) > 80 {
		e.Actor = e.Actor[:80]
	}
	_, err = l.st.Append(ctx, key, ops.Action, store.AuditRow{Time: e.Time, Actor: e.Actor,
		Action: ops.Action(e.Action), Detail: e.Detail, IP: e.IP})
	if err != nil {
		return err
	}
	l.wake()
	return nil
}

func (l *Log) wake() {
	select {
	case l.poke <- struct{}{}:
	default:
	}
}

func (l *Log) publish(r store.AuditRow) {
	data := map[string]any{"seq": r.Seq, "actor": r.Actor}
	if r.Detail != "" {
		data["detail"] = r.Detail
	}
	if r.IP != "" {
		data["ip"] = r.IP
	}
	l.o.Events.Publish(r.Action, data)
}

// Recorder returns Record as a function that logs failures instead of
// returning them: an audit write never undoes the change it records.
func (l *Log) Recorder() func(context.Context, Entry) {
	return func(ctx context.Context, e Entry) {
		if err := l.Record(ctx, e); err != nil {
			l.o.Log.Error("audit write failed", "action", e.Action, "err", err)
		}
	}
}

// Verify checks the whole chain.
func (l *Log) Verify(ctx context.Context) (store.AuditCheck, error) {
	key, err := l.signingKey()
	if err != nil {
		return store.AuditCheck{}, err
	}
	return l.st.VerifyAudit(ctx, key)
}

// Prune deletes entries older than retention and records that it did;
// it returns how many went.
func (l *Log) Prune(ctx context.Context, retention time.Duration) (int64, error) {
	key, err := l.signingKey()
	if err != nil {
		return 0, err
	}
	_, n, err := l.st.PruneAudit(ctx, key, ops.Action, time.Now().Add(-retention), "gateway")
	if n > 0 {
		l.wake()
	}
	return n, err
}

// Anchor signs the entries from before v0.9 when none was written since
// the upgrade, so filters see them under their new names. It opens the
// secret key only when there is something to sign.
func (l *Log) Anchor(ctx context.Context) error {
	if todo, err := l.st.Unanchored(ctx); err != nil || !todo {
		return err
	}
	key, err := l.signingKey()
	if err != nil {
		return err
	}
	return l.st.Anchor(ctx, key, ops.Action)
}

// Page returns up to limit entries matching f, newest first.
func (l *Log) Page(ctx context.Context, f store.AuditFilter, limit int) ([]store.AuditRow, error) {
	rows, err := l.st.AuditPage(ctx, f, limit)
	for i := range rows {
		rows[i] = display(rows[i])
	}
	return rows, err
}

// Each calls fn with every entry matching f, oldest first.
func (l *Log) Each(ctx context.Context, f store.AuditFilter, fn func(store.AuditRow) error) error {
	return l.st.EachAudit(ctx, f, func(r store.AuditRow) error { return fn(display(r)) })
}

// Actions lists the actions that occur, for filters.
func (l *Log) Actions(ctx context.Context) ([]string, error) {
	acts, err := l.st.AuditActions(ctx)
	seen := map[string]bool{}
	out := acts[:0]
	for _, a := range acts {
		if a = ops.Action(a); !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out, err
}

// display names entries not yet anchored the way signed ones are named.
func display(r store.AuditRow) store.AuditRow {
	r.Action = ops.Action(r.Action)
	if r.Legacy && r.MAC == nil {
		r.Actor = store.LegacyActor(r.Actor)
	}
	if r.Action == ops.AuditPruned {
		r.Detail = store.PrunedSummary(r.Detail)
	}
	return r
}
