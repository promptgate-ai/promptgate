// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"time"
)

// Bucket is one endpoint's traffic in one window of the per-minute stats.
type Bucket struct {
	Endpoint                    string
	Start                       time.Time
	Requests, Errors, Successes int64
	CostUSD                     float64
	P95                         time.Duration
}

// EndpointBuckets folds the per-minute stats of AI Gateway endpoints
// since a time into windows of width, oldest first per endpoint.
func (r *Reader) EndpointBuckets(ctx context.Context, since time.Time, width time.Duration) (map[string][]Bucket, error) {
	per := int64(width / time.Minute)
	rows, err := r.db.QueryContext(ctx, `SELECT minute, endpoint, requests, errors, cost_usd, dur_hist
		FROM rollups WHERE minute >= ? AND endpoint != '' ORDER BY minute`, since.Unix()/60)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type key struct {
		endpoint string
		slot     int64
	}
	acc := map[key]*Bucket{}
	hists := map[key]Hist{}
	var order []key
	for rows.Next() {
		var minute, req, errs int64
		var endpoint string
		var cost float64
		var raw []byte
		if err := rows.Scan(&minute, &endpoint, &req, &errs, &cost, &raw); err != nil {
			return nil, err
		}
		k := key{endpoint, minute / per}
		b, ok := acc[k]
		if !ok {
			b = &Bucket{Endpoint: endpoint, Start: time.Unix(k.slot*per*60, 0)}
			acc[k], hists[k] = b, Hist{}
			order = append(order, k)
		}
		b.Requests, b.Errors, b.CostUSD = b.Requests+req, b.Errors+errs, b.CostUSD+cost
		h, err := DecodeHist(raw)
		if err != nil {
			return nil, err
		}
		hists[k].Merge(h)
	}
	out := map[string][]Bucket{}
	for _, k := range order {
		b := acc[k]
		b.Successes = b.Requests - b.Errors
		b.P95 = hists[k].Quantile(95)
		out[k.endpoint] = append(out[k.endpoint], *b)
	}
	return out, rows.Err()
}

// Anomaly is a recorded anomaly of an endpoint.
type Anomaly struct {
	Bucket           time.Time
	Endpoint, Signal string
	Value, Median    float64
	Threshold        float64
	Requests         int64
}

// RecordAnomaly stores an anomaly; the same endpoint, signal and window
// is stored once. It reports whether it was new.
func (w *Writer) RecordAnomaly(a Anomaly) (bool, error) {
	res, err := w.db.Exec(`INSERT OR IGNORE INTO anomalies (bucket, endpoint, signal, value, median, threshold, requests)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, a.Bucket.Unix(), a.Endpoint, a.Signal, a.Value, a.Median, a.Threshold, a.Requests)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Anomalies lists anomalies since a time, newest first.
func (r *Reader) Anomalies(ctx context.Context, since time.Time) ([]Anomaly, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT bucket, endpoint, signal, value, median, threshold, requests
		FROM anomalies WHERE bucket >= ? ORDER BY bucket DESC, endpoint, signal`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Anomaly
	for rows.Next() {
		var a Anomaly
		var ts int64
		if err := rows.Scan(&ts, &a.Endpoint, &a.Signal, &a.Value, &a.Median, &a.Threshold, &a.Requests); err != nil {
			return nil, err
		}
		a.Bucket = time.Unix(ts, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}
