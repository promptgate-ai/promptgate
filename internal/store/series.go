// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"errors"
	"time"
)

// Point is the traffic of one window, for charts.
type Point struct {
	Start            time.Time
	Requests, Errors int64
	Tokens           int64 // input + output
	CostUSD          float64
}

// Series sums the per-minute stats since a time into windows of width
// (a whole number of minutes), oldest first. Windows without traffic
// are included, so the slice is a continuous axis up to now.
func (r *Reader) Series(ctx context.Context, since, now time.Time, width time.Duration) ([]Point, error) {
	per := int64(width / time.Minute)
	if per < 1 || width%time.Minute != 0 {
		return nil, errors.New("store: series width must be whole minutes")
	}
	first := since.Unix() / 60 / per
	last := now.Unix() / 60 / per
	if last < first {
		return nil, nil
	}
	points := make([]Point, last-first+1)
	for i := range points {
		points[i].Start = time.Unix((first+int64(i))*per*60, 0)
	}
	// SQLite sums per window; the minute is the rollups' leading key, so
	// this reads only the range asked for.
	rows, err := r.db.QueryContext(ctx, `SELECT minute / ?, SUM(requests), SUM(errors),
		SUM(input_tokens + output_tokens), SUM(cost_usd)
		FROM rollups WHERE minute >= ? AND minute <= ? GROUP BY minute / ?`,
		per, first*per, now.Unix()/60, per)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slot int64
		var p Point
		if err := rows.Scan(&slot, &p.Requests, &p.Errors, &p.Tokens, &p.CostUSD); err != nil {
			return nil, err
		}
		if i := slot - first; i >= 0 && i < int64(len(points)) {
			p.Start = points[i].Start
			points[i] = p
		}
	}
	return points, rows.Err()
}
