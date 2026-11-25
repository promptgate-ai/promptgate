// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// DeliveryFilter selects deliveries; zero fields select all.
type DeliveryFilter struct {
	Hook     string
	State    string
	BeforeID int64 // only older deliveries: paging
	Limit    int   // 0: 50
}

// Deliveries lists deliveries, newest first.
func (s *WebhookStore) Deliveries(ctx context.Context, f DeliveryFilter) ([]Delivery, error) {
	q, args := `SELECT `+deliveryColumns+` FROM webhook_deliveries WHERE 1 = 1`, []any{}
	if f.Hook != "" {
		q, args = q+` AND hook = ?`, append(args, f.Hook)
	}
	if f.State != "" {
		q, args = q+` AND state = ?`, append(args, f.State)
	}
	if f.BeforeID > 0 {
		q, args = q+` AND id < ?`, append(args, f.BeforeID)
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	return s.query(ctx, q+` ORDER BY id DESC LIMIT ?`, append(args, f.Limit)...)
}

// Delivery returns one delivery by id.
func (s *WebhookStore) Delivery(ctx context.Context, id int64) (Delivery, error) {
	ds, err := s.query(ctx, `SELECT `+deliveryColumns+` FROM webhook_deliveries WHERE id = ?`, id)
	if err != nil {
		return Delivery{}, err
	}
	if len(ds) == 0 {
		return Delivery{}, ErrNoDelivery
	}
	return ds[0], nil
}

// Redeliver queues finished deliveries again, attempts reset, due now:
// the ids given, or with hook and no ids every failed one of that hook.
// Pending deliveries are left alone. It reports how many were queued.
func (s *WebhookStore) Redeliver(ctx context.Context, hook string, ids []int64, now time.Time) (int64, error) {
	set := `UPDATE webhook_deliveries SET state = ?, attempts = 0, next_at = ?, done_at = 0, last_status = 0,
		last_error = '', response = '', duration_ms = 0 WHERE state != ?`
	args := []any{DeliveryPending, now.UnixMilli(), DeliveryPending}
	var total int64
	if len(ids) == 0 {
		if hook == "" {
			return 0, errors.New("name a webhook or deliveries")
		}
		res, err := s.db.ExecContext(ctx, set+` AND state = ? AND hook = ?`, append(args, DeliveryFailed, hook)...)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	for _, id := range ids {
		res, err := s.db.ExecContext(ctx, set+` AND id = ?`, append(args, id)...)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

// PendingCounts returns each webhook's number of waiting deliveries.
func (s *WebhookStore) PendingCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT hook, COUNT(*) FROM webhook_deliveries WHERE state = ? GROUP BY hook`, DeliveryPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var hook string
		var n int
		if err := rows.Scan(&hook, &n); err != nil {
			return nil, err
		}
		out[hook] = n
	}
	return out, rows.Err()
}

// HookState sums up one webhook's queue.
type HookState struct {
	Pending   int
	Delivered int // since the given time
	Failed    int // given up since the given time
	// LastDelivered is the newest successful delivery; zero if none.
	LastDelivered time.Time
	// Failing: the oldest pending delivery has failed attempts. Since is
	// when it was queued, LastError what its last attempt found.
	Failing   bool
	Since     time.Time
	LastError string
	Attempts  int
}

// HookStates sums up every webhook's queue; finished deliveries count
// from since.
func (s *WebhookStore) HookStates(ctx context.Context, since time.Time) (map[string]HookState, error) {
	out := map[string]HookState{}
	rows, err := s.db.QueryContext(ctx, `SELECT hook,
		SUM(state = 'pending'),
		SUM(state = 'delivered' AND done_at >= ?),
		SUM(state = 'failed' AND done_at >= ?),
		MAX(CASE WHEN state = 'delivered' THEN done_at ELSE 0 END)
		FROM webhook_deliveries GROUP BY hook`, since.UnixMilli(), since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hook string
		var st HookState
		var last sql.NullInt64
		if err := rows.Scan(&hook, &st.Pending, &st.Delivered, &st.Failed, &last); err != nil {
			return nil, err
		}
		if last.Int64 > 0 {
			st.LastDelivered = time.UnixMilli(last.Int64)
		}
		out[hook] = st
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	heads, err := s.query(ctx, heads+` AND attempts > 0`)
	if err != nil {
		return nil, err
	}
	for _, d := range heads {
		st := out[d.Hook]
		st.Failing, st.Since, st.LastError, st.Attempts = true, d.Created, d.LastError, d.Attempts
		out[d.Hook] = st
	}
	return out, nil
}
