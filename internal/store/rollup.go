// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"database/sql"
	"errors"
	"time"
)

type rollupKey struct {
	minute                         int64
	provider, model, key, endpoint string
}

type rollup struct {
	requests, errors, input, output, cache, unpriced int64
	cost                                             float64
	dur, ttfb                                        Hist
}

func newRollup() *rollup { return &rollup{dur: Hist{}, ttfb: Hist{}} }

// rollups is the writer's in-memory aggregate state. It is owned by the
// writer goroutine; no locking needed.
type rollups struct {
	table string // rollups, mcp_rollups or api_rollups
	m     map[rollupKey]*rollup
	dirty map[rollupKey]bool
}

func newRollups(table string) *rollups {
	return &rollups{table: table, m: map[rollupKey]*rollup{}, dirty: map[rollupKey]bool{}}
}

// row is what one request contributes.
type row struct {
	key                  rollupKey
	status               int
	input, output, cache int64
	cost                 float64
	priced               bool
	duration, ttfb       time.Duration
}

// add folds one request into its minute. A minute that is no longer in
// memory (a long stream finishing late) is loaded from the database
// first, so late arrivals merge instead of overwriting.
func (r *rollups) add(tx *sql.Tx, x row) error {
	agg, ok := r.m[x.key]
	if !ok {
		var err error
		if agg, err = load(tx, r.table, x.key); err != nil {
			return err
		}
		r.m[x.key] = agg
	}
	agg.requests++
	agg.input += x.input
	agg.output += x.output
	agg.cache += x.cache
	agg.cost += x.cost
	if x.status >= 400 {
		agg.errors++
	} else {
		if !x.priced {
			agg.unpriced++
		}
		agg.dur.Add(x.duration.Microseconds())
		agg.ttfb.Add(x.ttfb.Microseconds())
	}
	r.dirty[x.key] = true
	return nil
}

func load(tx *sql.Tx, table string, k rollupKey) (*rollup, error) {
	agg := newRollup()
	var dur, ttfb []byte
	err := tx.QueryRow(`SELECT requests, errors, input_tokens, output_tokens, cache_tokens, cost_usd, unpriced,
		dur_hist, ttfb_hist FROM `+table+` WHERE minute = ? AND provider = ? AND model = ? AND key_name = ? AND endpoint = ?`,
		k.minute, k.provider, k.model, k.key, k.endpoint).Scan(&agg.requests, &agg.errors, &agg.input, &agg.output,
		&agg.cache, &agg.cost, &agg.unpriced, &dur, &ttfb)
	if errors.Is(err, sql.ErrNoRows) {
		return agg, nil
	}
	if err != nil {
		return nil, err
	}
	if agg.dur, err = DecodeHist(dur); err != nil {
		return nil, err
	}
	agg.ttfb, err = DecodeHist(ttfb)
	return agg, err
}

// write stores every changed aggregate in tx.
func (r *rollups) write(tx *sql.Tx) error {
	if len(r.dirty) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO ` + r.table + ` (minute, provider, model, key_name, endpoint, requests,
		errors, input_tokens, output_tokens, cache_tokens, cost_usd, unpriced, dur_hist, ttfb_hist)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k := range r.dirty {
		a := r.m[k]
		if _, err := stmt.Exec(k.minute, k.provider, k.model, k.key, k.endpoint, a.requests, a.errors, a.input, a.output,
			a.cache, a.cost, a.unpriced, a.dur.Encode(), a.ttfb.Encode()); err != nil {
			return err
		}
	}
	return nil
}

// committed clears the dirty set and evicts minutes older than keep, which
// are safely in the database.
func (r *rollups) committed(now time.Time, keep time.Duration) {
	clear(r.dirty)
	cutoff := now.Add(-keep).Unix() / 60
	for k := range r.m {
		if k.minute < cutoff {
			delete(r.m, k)
		}
	}
}

// reset drops in-memory state after a failed transaction; the next
// request of each minute reloads it from the database.
func (r *rollups) reset() {
	clear(r.m)
	clear(r.dirty)
}
