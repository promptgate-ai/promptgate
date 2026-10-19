// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"sort"
	"time"
)

// UserStats aggregates requests per end user and key from the day of
// since (in loc, the budget time zone) on, optionally for one key. It
// reads the daily per-user totals, so it counts whole days and has no
// latency figures. Biggest spenders come first; top > 0 keeps that
// many.
func (r *Reader) UserStats(ctx context.Context, since time.Time, loc *time.Location, key string, top int) ([]Stat, error) {
	q := `SELECT user_id, key_name, SUM(requests), SUM(errors), SUM(input_tokens), SUM(output_tokens),
		SUM(cost_usd), SUM(unpriced) FROM user_daily WHERE day >= ?`
	args := []any{Day(since, loc)}
	if key != "" {
		q += ` AND key_name = ?`
		args = append(args, key)
	}
	rows, err := r.db.QueryContext(ctx, q+` GROUP BY user_id, key_name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stat
	for rows.Next() {
		var s Stat
		if err := rows.Scan(&s.Group, &s.Key, &s.Requests, &s.Errors, &s.Input, &s.Output, &s.Cost, &s.Unpriced); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Cost != b.Cost {
			return a.Cost > b.Cost
		}
		if a.Requests != b.Requests {
			return a.Requests > b.Requests
		}
		return a.Group+"\x00"+a.Key < b.Group+"\x00"+b.Key
	})
	if top > 0 && len(out) > top {
		out = out[:top]
	}
	return out, nil
}

// UserSpending sums cost and tokens per key and end user since the
// start of the month, with the share of the current day, from the daily
// per-user totals (days in loc). It restores user budgets after a
// restart, also when individual request rows are already pruned.
func (r *Reader) UserSpending(ctx context.Context, dayStart, monthStart time.Time, loc *time.Location) (map[[2]string]Spend, error) {
	day := Day(dayStart, loc)
	rows, err := r.db.QueryContext(ctx, `SELECT key_name, user_id,
		SUM(cost_usd), SUM(input_tokens + output_tokens + cache_tokens),
		SUM(CASE WHEN day >= ?1 THEN cost_usd ELSE 0 END),
		SUM(CASE WHEN day >= ?1 THEN input_tokens + output_tokens + cache_tokens ELSE 0 END)
		FROM user_daily WHERE day >= ?2 GROUP BY key_name, user_id`, day, Day(monthStart, loc))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[[2]string]Spend{}
	for rows.Next() {
		var key, user string
		var s Spend
		if err := rows.Scan(&key, &user, &s.MonthUSD, &s.MonthTokens, &s.DayUSD, &s.DayTokens); err != nil {
			return nil, err
		}
		out[[2]string{key, user}] = s
	}
	return out, rows.Err()
}
