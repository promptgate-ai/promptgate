// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

type dayKey struct{ day, provider, model, key, endpoint, version string }

// days sums one batch per day and dimension; write adds the sums to the
// stored rows, like userDays. It remembers the last day's bounds, so a
// batch formats its date once rather than per request.
type days struct {
	m          map[dayKey]*userDay
	name       string
	start, end int64 // unix seconds of the remembered day
}

func newDays() *days { return &days{m: map[dayKey]*userDay{}} }

func (d *days) day(t time.Time, loc *time.Location) string {
	if s := t.Unix(); s >= d.start && s < d.end {
		return d.name
	}
	l := t.In(loc)
	y, m, dd := l.Date()
	first := time.Date(y, m, dd, 0, 0, 0, 0, loc)
	d.name, d.start, d.end = l.Format(time.DateOnly), first.Unix(), first.AddDate(0, 0, 1).Unix()
	return d.name
}

func (d *days) add(e event.Event, x row, loc *time.Location) {
	k := dayKey{d.day(e.Time, loc), x.key.provider, x.key.model, x.key.key, x.key.endpoint, e.Extras().EndpointVersion}
	t := d.m[k]
	if t == nil {
		t = &userDay{}
		d.m[k] = t
	}
	t.requests++
	t.input += x.input
	t.output += x.output
	t.cache += x.cache
	t.cost += x.cost
	switch {
	case x.status >= 400:
		t.errors++
	case !x.priced:
		t.unpriced++
	}
}

func (d *days) write(tx *sql.Tx) error {
	if len(d.m) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT INTO daily (day, provider, model, key_name, endpoint, endpoint_version, requests, errors,
		input_tokens, output_tokens, cache_tokens, cost_usd, unpriced) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (day, provider, model, key_name, endpoint, endpoint_version) DO UPDATE SET
		requests = requests + excluded.requests, errors = errors + excluded.errors,
		input_tokens = input_tokens + excluded.input_tokens, output_tokens = output_tokens + excluded.output_tokens,
		cache_tokens = cache_tokens + excluded.cache_tokens, cost_usd = cost_usd + excluded.cost_usd,
		unpriced = unpriced + excluded.unpriced`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, t := range d.m {
		if _, err := stmt.Exec(k.day, k.provider, k.model, k.key, k.endpoint, k.version, t.requests, t.errors,
			t.input, t.output, t.cache, t.cost, t.unpriced); err != nil {
			return err
		}
	}
	clear(d.m)
	return nil
}

// DayPoint is the traffic of one day.
type DayPoint struct {
	Day              string // YYYY-MM-DD
	Requests, Errors int64
	Tokens           int64
	CostUSD          float64
}

// Daily sums each day from first to last (YYYY-MM-DD, inclusive), oldest
// first; days without traffic are left out.
func (r *Reader) Daily(ctx context.Context, first, last string) ([]DayPoint, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT day, SUM(requests), SUM(errors), SUM(input_tokens + output_tokens), SUM(cost_usd)
		FROM daily WHERE day >= ? AND day <= ? GROUP BY day ORDER BY day`, first, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayPoint
	for rows.Next() {
		var p DayPoint
		if err := rows.Scan(&p.Day, &p.Requests, &p.Errors, &p.Tokens, &p.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
