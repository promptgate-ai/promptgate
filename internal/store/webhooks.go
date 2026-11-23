// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Delivery states.
const (
	DeliveryPending   = "pending"
	DeliveryDelivered = "delivered"
	DeliveryFailed    = "failed"
)

// ErrNoDelivery is returned for an unknown delivery.
var ErrNoDelivery = errors.New("no such delivery")

// Delivery is one event on its way to one webhook.
type Delivery struct {
	ID                  int64
	Hook                string
	EventID, EventType  string
	Payload             []byte
	State               string
	Attempts            int
	Created, NextAt     time.Time
	DoneAt              time.Time // zero while pending
	LastStatus          int
	LastError, Response string
	Duration            time.Duration // of the last attempt
}

// WebhookStore keeps the delivery queue in the request log database.
type WebhookStore struct{ db *sql.DB }

// OpenWebhooks opens (and creates or migrates) the database at path.
func OpenWebhooks(path string) (*WebhookStore, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := open(path, false)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer per process
	if err := migrate(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	return &WebhookStore{db: db}, nil
}

// Close releases the connection.
func (s *WebhookStore) Close() error { return s.db.Close() }

// Enqueue adds an event for hook unless the hook already has max
// pending deliveries (a receiver down for long under heavy traffic): it
// reports whether the event was queued. An event queued twice stays one
// delivery.
func (s *WebhookStore) Enqueue(ctx context.Context, hook, eventID, eventType string, payload []byte, now time.Time, max int) (bool, error) {
	var pending int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM webhook_deliveries WHERE state = ? AND hook = ?`,
		DeliveryPending, hook).Scan(&pending); err != nil {
		return false, err
	}
	if pending >= max {
		return false, nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO webhook_deliveries (hook, event_id, event_type, payload, created, next_at)
		VALUES (?, ?, ?, ?, ?, ?)`, hook, eventID, eventType, payload, now.UnixMilli(), now.UnixMilli())
	return err == nil, err
}

const deliveryColumns = `id, hook, event_id, event_type, payload, state, attempts, created, next_at, done_at,
	last_status, last_error, response, duration_ms`

// heads selects each hook's oldest pending delivery: deliveries to one
// hook go out in order, one at a time.
const heads = `SELECT ` + deliveryColumns + ` FROM webhook_deliveries WHERE id IN
	(SELECT MIN(id) FROM webhook_deliveries WHERE state = 'pending' GROUP BY hook)`

// Due returns the deliveries to attempt now: the oldest pending one of
// each hook, when its next attempt is due.
func (s *WebhookStore) Due(ctx context.Context, now time.Time) ([]Delivery, error) {
	return s.query(ctx, heads+` AND next_at <= ? ORDER BY id`, now.UnixMilli())
}

// NextDue reports when the next delivery is due; false when none is
// pending.
func (s *WebhookStore) NextDue(ctx context.Context) (time.Time, bool, error) {
	var next sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(next_at) FROM (`+heads+`)`).Scan(&next)
	if err != nil || !next.Valid {
		return time.Time{}, false, err
	}
	return time.UnixMilli(next.Int64), true, nil
}

// Finish records an attempt: d's State, Attempts, NextAt, DoneAt,
// LastStatus, LastError, Response and Duration.
func (s *WebhookStore) Finish(ctx context.Context, d Delivery) error {
	var done int64
	if !d.DoneAt.IsZero() {
		done = d.DoneAt.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE webhook_deliveries SET state = ?, attempts = ?, next_at = ?, done_at = ?,
		last_status = ?, last_error = ?, response = ?, duration_ms = ? WHERE id = ?`,
		d.State, d.Attempts, d.NextAt.UnixMilli(), done, d.LastStatus, d.LastError, d.Response, d.Duration.Milliseconds(), d.ID)
	return err
}

// FailOrphans gives up the pending deliveries of hooks no longer
// configured (or disabled), so they don't wait forever.
func (s *WebhookStore) FailOrphans(ctx context.Context, live []string, now time.Time) (int64, error) {
	q, args := `UPDATE webhook_deliveries SET state = ?, done_at = ?, last_error = ? WHERE state = ?`,
		[]any{DeliveryFailed, now.UnixMilli(), "the webhook was removed or disabled", DeliveryPending}
	if len(live) > 0 {
		q += ` AND hook NOT IN (?` + strings.Repeat(",?", len(live)-1) + `)`
		for _, h := range live {
			args = append(args, h)
		}
	}
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneDeliveries deletes finished deliveries done before cutoff.
func (s *WebhookStore) PruneDeliveries(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE state != ? AND done_at < ?`,
		DeliveryPending, cutoff.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *WebhookStore) query(ctx context.Context, q string, args ...any) ([]Delivery, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		var created, next, done, dur int64
		if err := rows.Scan(&d.ID, &d.Hook, &d.EventID, &d.EventType, &d.Payload, &d.State, &d.Attempts, &created,
			&next, &done, &d.LastStatus, &d.LastError, &d.Response, &dur); err != nil {
			return nil, err
		}
		d.Created, d.NextAt, d.Duration = time.UnixMilli(created), time.UnixMilli(next), time.Duration(dur)*time.Millisecond
		if done > 0 {
			d.DoneAt = time.UnixMilli(done)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
