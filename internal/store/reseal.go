// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Bodies from before v0.10, or written while no key was given, are
// sealed in the background, a bounded batch at a time with a pause in
// between, so new requests keep their turn on the one write connection.
const (
	resealRows  = 64
	resealBytes = 32 << 20 // per batch: two 1 MB bodies a row can't run away with memory
	resealPause = 20 * time.Millisecond
)

// resealOld seals every plain body in the log, then lets SQLite zero the
// pages that held them and empties the WAL, so the plain text doesn't
// linger in the file. It returns when done or when ctx ends.
func (w *Writer) resealOld(ctx context.Context) {
	defer close(w.resealed)
	total, err := w.resealAll(ctx)
	switch {
	case err != nil && !errors.Is(err, context.Canceled):
		w.opts.Log.Error("encrypting older request content failed", "sealed", total, "err", err)
	case total > 0:
		w.opts.Log.Info("encrypted request content stored before encryption", "rows", total)
	}
}

func (w *Writer) resealAll(ctx context.Context) (int, error) {
	// ON zeroes every freed page; the write connection is shared, so it
	// goes back to FAST (zero where it costs no extra I/O) afterwards.
	if _, err := w.db.ExecContext(ctx, `PRAGMA secure_delete = ON`); err != nil {
		return 0, err
	}
	defer func() { _, _ = w.db.Exec(`PRAGMA secure_delete = FAST`) }()
	total, after := 0, int64(0)
	for {
		n, last, err := w.resealBatch(ctx, after)
		total += n
		if err != nil || last == 0 {
			if total > 0 && err == nil {
				_, err = w.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
			}
			return total, err
		}
		after = last
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(resealPause):
		}
	}
}

type plainBodies struct {
	id, ms    int64
	req, resp []byte
}

// resealBatch seals the next plain rows after id after and returns the
// last id it looked at; 0 when none are left. The sealing happens
// between reading and writing, so the write lock is held only for the
// updates.
func (w *Writer) resealBatch(ctx context.Context, after int64) (sealed int, last int64, err error) {
	batch, err := plainAfter(ctx, w.db, after)
	if err != nil || len(batch) == 0 {
		return 0, 0, err
	}
	for i, b := range batch {
		batch[i].req = sealBody(w.opts.Sealer, b.req, "request_body", b.ms)
		batch[i].resp = sealBody(w.opts.Sealer, b.resp, "response_body", b.ms)
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback() // no-op after Commit
	for _, b := range batch {
		// sealed = 0 again: a row pruned or changed meanwhile is left alone.
		_, err := tx.ExecContext(ctx, `UPDATE requests SET request_body = ?, response_body = ?, sealed = ? WHERE id = ? AND sealed = 0`,
			nilIfEmpty(b.req), nilIfEmpty(b.resp), bodySealed, b.id)
		if err != nil {
			return 0, 0, err
		}
	}
	return len(batch), batch[len(batch)-1].id, tx.Commit()
}

func plainAfter(ctx context.Context, db *sql.DB, after int64) ([]plainBodies, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, ts, request_body, response_body FROM requests
		WHERE id > ? AND sealed = 0 AND (request_body IS NOT NULL OR response_body IS NOT NULL)
		ORDER BY id LIMIT ?`, after, resealRows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []plainBodies
	size := 0
	for rows.Next() && size < resealBytes {
		var b plainBodies
		if err := rows.Scan(&b.id, &b.ms, &b.req, &b.resp); err != nil {
			return nil, err
		}
		size += len(b.req) + len(b.resp)
		out = append(out, b)
	}
	return out, rows.Err()
}
