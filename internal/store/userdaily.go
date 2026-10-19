// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"database/sql"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

// Day is the user_daily key of t: its date in loc.
func Day(t time.Time, loc *time.Location) string { return t.In(loc).Format(time.DateOnly) }

type userDayKey struct{ day, key, user string }

type userDay struct {
	requests, errors, input, output, cache, unpriced int64
	cost                                             float64
}

// userDays sums one batch per day, key and user; write adds the sums to
// the stored rows, so the writer keeps no per-user state between batches
// — memory stays flat however many users there are.
type userDays map[userDayKey]*userDay

func (u userDays) add(e event.Event, x row, loc *time.Location) {
	if e.User == "" {
		return
	}
	k := userDayKey{Day(e.Time, loc), e.Key, e.User}
	d := u[k]
	if d == nil {
		d = &userDay{}
		u[k] = d
	}
	d.requests++
	d.input += x.input
	d.output += x.output
	d.cache += x.cache
	d.cost += x.cost
	switch {
	case x.status >= 400:
		d.errors++
	case !x.priced:
		d.unpriced++
	}
}

func (u userDays) write(tx *sql.Tx) error {
	if len(u) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT INTO user_daily (day, key_name, user_id, requests, errors,
		input_tokens, output_tokens, cache_tokens, cost_usd, unpriced) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (day, key_name, user_id) DO UPDATE SET
		requests = requests + excluded.requests, errors = errors + excluded.errors,
		input_tokens = input_tokens + excluded.input_tokens, output_tokens = output_tokens + excluded.output_tokens,
		cache_tokens = cache_tokens + excluded.cache_tokens, cost_usd = cost_usd + excluded.cost_usd,
		unpriced = unpriced + excluded.unpriced`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, d := range u {
		if _, err := stmt.Exec(k.day, k.key, k.user, d.requests, d.errors, d.input, d.output, d.cache, d.cost, d.unpriced); err != nil {
			return err
		}
	}
	clear(u)
	return nil
}
