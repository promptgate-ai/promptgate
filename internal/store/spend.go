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

// Spending is what each key, provider and AI Gateway endpoint used.
type Spending struct {
	Keys, Providers, Endpoints map[string]Spend
}

// Spending sums cost and tokens per key, provider and endpoint since the
// start of the month, with the share since the start of the day
// alongside. It restores budget counters after a restart.
func (r *Reader) Spending(ctx context.Context, dayStart, monthStart time.Time) (Spending, error) {
	out := Spending{Keys: map[string]Spend{}, Providers: map[string]Spend{}, Endpoints: map[string]Spend{}}
	rows, err := r.db.QueryContext(ctx, `SELECT key_name, provider, endpoint,
		SUM(cost_usd), SUM(input_tokens + output_tokens + cache_tokens),
		SUM(CASE WHEN minute >= ?1 THEN cost_usd ELSE 0 END),
		SUM(CASE WHEN minute >= ?1 THEN input_tokens + output_tokens + cache_tokens ELSE 0 END)
		FROM rollups WHERE minute >= ?2 GROUP BY key_name, provider, endpoint`,
		dayStart.Unix()/60, monthStart.Unix()/60)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, provider, endpoint string
		var s Spend
		if err := rows.Scan(&key, &provider, &endpoint, &s.MonthUSD, &s.MonthTokens, &s.DayUSD, &s.DayTokens); err != nil {
			return out, err
		}
		out.Keys[key] = out.Keys[key].add(s)
		out.Providers[provider] = out.Providers[provider].add(s)
		if endpoint != "" {
			out.Endpoints[endpoint] = out.Endpoints[endpoint].add(s)
		}
	}
	return out, rows.Err()
}

func (s Spend) add(o Spend) Spend {
	return Spend{s.DayUSD + o.DayUSD, s.MonthUSD + o.MonthUSD, s.DayTokens + o.DayTokens, s.MonthTokens + o.MonthTokens}
}
