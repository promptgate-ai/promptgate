// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"time"
)

// Spend is what a key or provider used in the current day and month.
type Spend struct {
	DayUSD, MonthUSD       float64
	DayTokens, MonthTokens int64
}

// Spending sums cost and tokens per key and per provider since the start
// of the month, with the share since the start of the day alongside. It
// restores budget counters after a restart.
func (r *Reader) Spending(ctx context.Context, dayStart, monthStart time.Time) (keys, providers map[string]Spend, err error) {
	rows, err := r.db.QueryContext(ctx, `SELECT key_name, provider,
		SUM(cost_usd), SUM(input_tokens + output_tokens + cache_tokens),
		SUM(CASE WHEN minute >= ?1 THEN cost_usd ELSE 0 END),
		SUM(CASE WHEN minute >= ?1 THEN input_tokens + output_tokens + cache_tokens ELSE 0 END)
		FROM rollups WHERE minute >= ?2 GROUP BY key_name, provider`,
		dayStart.Unix()/60, monthStart.Unix()/60)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	keys, providers = map[string]Spend{}, map[string]Spend{}
	for rows.Next() {
		var key, provider string
		var s Spend
		if err := rows.Scan(&key, &provider, &s.MonthUSD, &s.MonthTokens, &s.DayUSD, &s.DayTokens); err != nil {
			return nil, nil, err
		}
		keys[key] = keys[key].add(s)
		providers[provider] = providers[provider].add(s)
	}
	return keys, providers, rows.Err()
}

func (s Spend) add(o Spend) Spend {
	return Spend{s.DayUSD + o.DayUSD, s.MonthUSD + o.MonthUSD, s.DayTokens + o.DayTokens, s.MonthTokens + o.MonthTokens}
}
