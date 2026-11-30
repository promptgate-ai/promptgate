// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"time"
)

// Version is one loaded definition of an endpoint.
type Version struct {
	Endpoint, Version string
	FirstSeen         time.Time
	Config            []byte // the definition as JSON
	Requests          int64  // logged requests (History only)
}

// RecordVersions remembers endpoint versions the gateway loaded; known
// ones keep their first-seen time. It writes directly, not through the
// request queue: reloads are rare.
func (w *Writer) RecordVersions(vs []Version) error {
	if len(vs) == 0 {
		return nil
	}
	tx, err := w.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, v := range vs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO endpoint_versions (endpoint, version, first_seen, config)
			VALUES (?, ?, ?, ?)`, v.Endpoint, v.Version, v.FirstSeen.UnixMilli(), string(v.Config)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// History lists an endpoint's versions, newest first, with the number
// of requests each served — from the per-day totals, so it costs a few
// rows per day and counts as far back as logging.stats_retention.
func (r *Reader) History(ctx context.Context, endpoint string) ([]Version, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT v.version, v.first_seen, v.config,
		(SELECT COALESCE(SUM(d.requests), 0) FROM daily d WHERE d.endpoint = v.endpoint AND d.endpoint_version = v.version)
		FROM endpoint_versions v WHERE v.endpoint = ? ORDER BY v.first_seen DESC, v.version`, endpoint)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		v := Version{Endpoint: endpoint}
		var ms int64
		var cfg string
		if err := rows.Scan(&v.Version, &ms, &cfg, &v.Requests); err != nil {
			return nil, err
		}
		v.FirstSeen, v.Config = time.UnixMilli(ms), []byte(cfg)
		out = append(out, v)
	}
	return out, rows.Err()
}

// Get returns one logged request with its bodies (nil unless
// logging.bodies was on). Bodies encrypted with a key r doesn't have
// come back as nil with ErrSealed, the row still filled.
func (r *Reader) Get(ctx context.Context, id int64) (Row, []byte, []byte, error) {
	rows, err := r.Recent(ctx, Filter{Follow: true, AfterID: id - 1}, 1)
	if err != nil {
		return Row{}, nil, nil, err
	}
	if len(rows) == 0 || rows[0].ID != id {
		return Row{}, nil, nil, ErrNoRow
	}
	var req, resp []byte
	var format int
	err = r.db.QueryRowContext(ctx, `SELECT request_body, response_body, sealed FROM requests WHERE id = ?`, id).
		Scan(&req, &resp, &format)
	if err != nil || format == bodyPlain {
		return rows[0], req, resp, err
	}
	ms := rows[0].Time.UnixMilli()
	if req, err = openBody(r.sealer, req, "request_body", ms); err != nil {
		return rows[0], nil, nil, err
	}
	resp, err = openBody(r.sealer, resp, "response_body", ms)
	if err != nil {
		return rows[0], nil, nil, err
	}
	return rows[0], req, resp, nil
}
