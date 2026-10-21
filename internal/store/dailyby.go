// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"fmt"
)

// DayGroup is one group's traffic on one day.
type DayGroup struct {
	Day                                              string // YYYY-MM-DD in budgets.timezone
	Group                                            string // the provider, model, key, endpoint or end user
	Key                                              string // the pg_ key of an end user (by "user" only)
	Requests, Errors, Input, Output, Cache, Unpriced int64
	CostUSD                                          float64
}

// dailyColumns whitelists what DailyBy groups by.
var dailyColumns = map[string]string{"": "''", "provider": "provider", "model": "model", "key": "key_name", "endpoint": "endpoint"}

// DailyBy sums each day from first to last (YYYY-MM-DD, inclusive) per
// provider, model, key, endpoint or end user ("" for no grouping),
// oldest day first. It reads the per-day totals, so months cost a few
// rows per day.
func (r *Reader) DailyBy(ctx context.Context, first, last, by string) ([]DayGroup, error) {
	var q string
	if by == "user" {
		q = `SELECT day, user_id, key_name, SUM(requests), SUM(errors), SUM(input_tokens), SUM(output_tokens),
			SUM(cache_tokens), SUM(unpriced), SUM(cost_usd)
			FROM user_daily WHERE day >= ? AND day <= ? GROUP BY day, user_id, key_name ORDER BY day`
	} else {
		col, ok := dailyColumns[by]
		if !ok {
			return nil, fmt.Errorf("cannot group by %q (use provider, model, key, endpoint or user)", by)
		}
		q = fmt.Sprintf(`SELECT day, %s, '', SUM(requests), SUM(errors), SUM(input_tokens), SUM(output_tokens),
			SUM(cache_tokens), SUM(unpriced), SUM(cost_usd)
			FROM daily WHERE day >= ? AND day <= ? GROUP BY day, %s ORDER BY day`, col, col)
	}
	rows, err := r.db.QueryContext(ctx, q, first, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayGroup
	for rows.Next() {
		var g DayGroup
		if err := rows.Scan(&g.Day, &g.Group, &g.Key, &g.Requests, &g.Errors, &g.Input, &g.Output,
			&g.Cache, &g.Unpriced, &g.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// LastDays returns the last day each key had traffic (YYYY-MM-DD in
// budgets.timezone), from the per-day totals: cheap however many
// requests were logged.
func (r *Reader) LastDays(ctx context.Context) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT key_name, MAX(day) FROM daily WHERE key_name != '' GROUP BY key_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, d string
		if err := rows.Scan(&k, &d); err != nil {
			return nil, err
		}
		out[k] = d
	}
	return out, rows.Err()
}

// Unpriced lists the provider and model pairs that answered requests
// without a known price between first and last (YYYY-MM-DD), most first.
func (r *Reader) Unpriced(ctx context.Context, first, last string) ([]DayGroup, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT provider, model, SUM(unpriced) FROM daily
		WHERE day >= ? AND day <= ? AND unpriced > 0 GROUP BY provider, model ORDER BY 3 DESC, 1, 2`, first, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayGroup
	for rows.Next() {
		var g DayGroup
		if err := rows.Scan(&g.Key, &g.Group, &g.Unpriced); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
