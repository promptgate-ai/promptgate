// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package store persists the request log in SQLite. One writer goroutine
// drains a bounded queue in batches, each batch in a single transaction,
// so concurrent requests never contend for the database (the class of
// "database is locked" failures the Laravel version hit under load).
// Readers (CLI, later UI) use separate read-only connections; WAL mode
// keeps them from blocking the writer.
package store

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no cgo
)

// migrations are applied in order; the index is the schema version.
var migrations = []string{
	`CREATE TABLE requests (
		id            INTEGER PRIMARY KEY,
		ts            INTEGER NOT NULL,          -- unix milliseconds
		route         TEXT    NOT NULL,
		provider      TEXT    NOT NULL DEFAULT '',
		model         TEXT    NOT NULL DEFAULT '',
		key_name      TEXT    NOT NULL DEFAULT '',
		stream        INTEGER NOT NULL DEFAULT 0,
		status        INTEGER NOT NULL,
		bytes         INTEGER NOT NULL DEFAULT 0,
		ttfb_us       INTEGER NOT NULL DEFAULT 0,
		duration_us   INTEGER NOT NULL DEFAULT 0,
		input_tokens  INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_tokens  INTEGER NOT NULL DEFAULT 0,
		cost_usd      REAL,                      -- NULL when the model has no price
		error         TEXT    NOT NULL DEFAULT ''
	);
	-- One index only: every query is bounded by a time window, and each
	-- extra (text) index costs measurable insert throughput.
	CREATE INDEX requests_ts ON requests (ts);

	-- Per-minute aggregates maintained by the writer; stats read these,
	-- so they stay instant no matter how many requests were logged.
	CREATE TABLE rollups (
		minute        INTEGER NOT NULL,          -- unix minutes
		provider      TEXT    NOT NULL,
		model         TEXT    NOT NULL,
		key_name      TEXT    NOT NULL,
		requests      INTEGER NOT NULL,
		errors        INTEGER NOT NULL,
		input_tokens  INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		cache_tokens  INTEGER NOT NULL,
		cost_usd      REAL    NOT NULL,
		unpriced      INTEGER NOT NULL,          -- successful requests without a price
		dur_hist      BLOB    NOT NULL,          -- latency histogram, successful requests
		ttfb_hist     BLOB    NOT NULL,
		PRIMARY KEY (minute, provider, model, key_name)
	) WITHOUT ROWID;`,

	// v2: failed attempts before the answer ("anthropic 529, openai
	// rate-limited") when a fallback served the request.
	`ALTER TABLE requests ADD COLUMN fallback TEXT NOT NULL DEFAULT '';`,

	// v3: what guardrails found ("pii: masked email×2"); kinds and
	// counts only, never the matched text.
	`ALTER TABLE requests ADD COLUMN guard TEXT NOT NULL DEFAULT '';`,

	// v4: the end user a request is for, and per-user daily totals —
	// stats and budget restore per user without scanning requests, and
	// without multiplying the per-minute rollups by the number of users.
	`ALTER TABLE requests ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
	CREATE TABLE user_daily (
		day           TEXT    NOT NULL,          -- YYYY-MM-DD in the budget time zone
		key_name      TEXT    NOT NULL,
		user_id       TEXT    NOT NULL,
		requests      INTEGER NOT NULL,
		errors        INTEGER NOT NULL,
		input_tokens  INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		cache_tokens  INTEGER NOT NULL,
		cost_usd      REAL    NOT NULL,
		unpriced      INTEGER NOT NULL,
		PRIMARY KEY (day, key_name, user_id)
	) WITHOUT ROWID;`,

	// v5: the AI Gateway endpoint (and its version) a request went
	// through. Rollups gain the endpoint as a dimension: endpoints are a
	// handful of configured names, so this adds rows only where traffic
	// really differs. SQLite can't change a primary key, so the table is
	// rebuilt.
	`ALTER TABLE requests ADD COLUMN endpoint TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN endpoint_version TEXT NOT NULL DEFAULT '';
	CREATE TABLE rollups_v5 (
		minute        INTEGER NOT NULL,
		provider      TEXT    NOT NULL,
		model         TEXT    NOT NULL,
		key_name      TEXT    NOT NULL,
		endpoint      TEXT    NOT NULL,
		requests      INTEGER NOT NULL,
		errors        INTEGER NOT NULL,
		input_tokens  INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		cache_tokens  INTEGER NOT NULL,
		cost_usd      REAL    NOT NULL,
		unpriced      INTEGER NOT NULL,
		dur_hist      BLOB    NOT NULL,
		ttfb_hist     BLOB    NOT NULL,
		PRIMARY KEY (minute, provider, model, key_name, endpoint)
	) WITHOUT ROWID;
	INSERT INTO rollups_v5 SELECT minute, provider, model, key_name, '', requests, errors, input_tokens,
		output_tokens, cache_tokens, cost_usd, unpriced, dur_hist, ttfb_hist FROM rollups;
	DROP TABLE rollups;
	ALTER TABLE rollups_v5 RENAME TO rollups;`,

	// v6: the endpoint route that picked the model.
	`ALTER TABLE requests ADD COLUMN route_rule TEXT NOT NULL DEFAULT '';`,

	// v7: the endpoint session a request belongs to.
	`ALTER TABLE requests ADD COLUMN session_id TEXT NOT NULL DEFAULT '';`,

	// v8: answers served from the endpoint cache.
	`ALTER TABLE requests ADD COLUMN cache_hit INTEGER NOT NULL DEFAULT 0;`,

	// v9: request and response bodies (logging.bodies), and every
	// endpoint version the gateway loaded, for history and diff.
	`ALTER TABLE requests ADD COLUMN request_body BLOB;
	ALTER TABLE requests ADD COLUMN response_body BLOB;
	CREATE TABLE endpoint_versions (
		endpoint   TEXT    NOT NULL,
		version    TEXT    NOT NULL,
		first_seen INTEGER NOT NULL,          -- unix milliseconds
		config     TEXT    NOT NULL,          -- the definition as JSON
		PRIMARY KEY (endpoint, version)
	) WITHOUT ROWID;`,

	// v10: endpoint anomalies, one row per endpoint, signal and window.
	`CREATE TABLE anomalies (
		bucket    INTEGER NOT NULL,          -- window start, unix seconds
		endpoint  TEXT    NOT NULL,
		signal    TEXT    NOT NULL,          -- error_rate, latency_p95, spend
		value     REAL    NOT NULL,
		median    REAL    NOT NULL,
		threshold REAL    NOT NULL,
		requests  INTEGER NOT NULL,
		PRIMARY KEY (bucket, endpoint, signal)
	) WITHOUT ROWID;`,

	// v11: web UI accounts, their sessions (only a hash of each token)
	// and an audit trail of logins and changes.
	`CREATE TABLE ui_users (
		name        TEXT    PRIMARY KEY,
		hash        TEXT    NOT NULL,          -- pbkdf2-sha256$…
		must_change INTEGER NOT NULL DEFAULT 0,
		created     INTEGER NOT NULL,          -- unix milliseconds
		last_login  INTEGER NOT NULL DEFAULT 0
	) WITHOUT ROWID;
	CREATE TABLE ui_sessions (
		token_hash BLOB    PRIMARY KEY,        -- SHA-256 of the cookie value
		user       TEXT    NOT NULL,
		created    INTEGER NOT NULL,
		seen       INTEGER NOT NULL
	) WITHOUT ROWID;
	CREATE TABLE ui_audit (
		id     INTEGER PRIMARY KEY,
		ts     INTEGER NOT NULL,
		user   TEXT    NOT NULL,
		action TEXT    NOT NULL,
		detail TEXT    NOT NULL DEFAULT '',
		ip     TEXT    NOT NULL DEFAULT ''
	);
	CREATE INDEX ui_audit_ts ON ui_audit (ts);`,

	// v12: per-day totals per provider, model, key and endpoint (and its
	// version), in budgets.timezone — charts over months read a few rows
	// per day instead of every minute, and endpoint versions count their
	// requests without scanning the log. Existing minutes are summed by
	// UTC day, without versions.
	`CREATE TABLE daily (
		day           TEXT    NOT NULL,          -- YYYY-MM-DD
		provider      TEXT    NOT NULL,
		model         TEXT    NOT NULL,
		key_name      TEXT    NOT NULL,
		endpoint      TEXT    NOT NULL,
		endpoint_version TEXT NOT NULL,
		requests      INTEGER NOT NULL,
		errors        INTEGER NOT NULL,
		input_tokens  INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		cache_tokens  INTEGER NOT NULL,
		cost_usd      REAL    NOT NULL,
		unpriced      INTEGER NOT NULL,
		PRIMARY KEY (day, provider, model, key_name, endpoint, endpoint_version)
	) WITHOUT ROWID;
	INSERT INTO daily SELECT date(minute * 60, 'unixepoch'), provider, model, key_name, endpoint, '',
		SUM(requests), SUM(errors), SUM(input_tokens), SUM(output_tokens), SUM(cache_tokens), SUM(cost_usd), SUM(unpriced)
		FROM rollups GROUP BY 1, 2, 3, 4, 5;`,

	// v13: MCP gateway requests. The log marks each row's surface; MCP
	// minutes go to their own rollups (provider = server, model = tool),
	// so model stats, cost, budgets and anomalies never see tool calls.
	`ALTER TABLE requests ADD COLUMN surface TEXT NOT NULL DEFAULT 'ai';
	CREATE TABLE mcp_rollups (
		minute        INTEGER NOT NULL,
		provider      TEXT    NOT NULL,          -- server
		model         TEXT    NOT NULL,          -- tool, prompt, resource or list method
		key_name      TEXT    NOT NULL,
		endpoint      TEXT    NOT NULL,          -- unused, keeps the rollup code shared
		requests      INTEGER NOT NULL,
		errors        INTEGER NOT NULL,
		input_tokens  INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		cache_tokens  INTEGER NOT NULL,
		cost_usd      REAL    NOT NULL,
		unpriced      INTEGER NOT NULL,
		dur_hist      BLOB    NOT NULL,
		ttfb_hist     BLOB    NOT NULL,
		PRIMARY KEY (minute, provider, model, key_name, endpoint)
	) WITHOUT ROWID;`,

	// v14: API Gateway requests, in their own rollups like MCP's
	// (provider = API, model = HTTP method).
	`CREATE TABLE api_rollups (
		minute        INTEGER NOT NULL,
		provider      TEXT    NOT NULL,          -- API
		model         TEXT    NOT NULL,          -- HTTP method
		key_name      TEXT    NOT NULL,
		endpoint      TEXT    NOT NULL,          -- unused, keeps the rollup code shared
		requests      INTEGER NOT NULL,
		errors        INTEGER NOT NULL,
		input_tokens  INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		cache_tokens  INTEGER NOT NULL,
		cost_usd      REAL    NOT NULL,
		unpriced      INTEGER NOT NULL,
		dur_hist      BLOB    NOT NULL,
		ttfb_hist     BLOB    NOT NULL,
		PRIMARY KEY (minute, provider, model, key_name, endpoint)
	) WITHOUT ROWID;`,
}

// pragmas tune SQLite for one writer plus concurrent readers.
const pragmas = `
	PRAGMA journal_mode = WAL;
	PRAGMA synchronous = NORMAL;
	PRAGMA busy_timeout = 5000;
	PRAGMA temp_store = MEMORY;`

func open(path string, readOnly bool) (*sql.DB, error) {
	dsn := "file:" + path
	if readOnly {
		dsn += "?mode=ro"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(pragmas); err != nil && !readOnly {
		db.Close()
		return nil, fmt.Errorf("store: %w", err)
	}
	return db, nil
}

// migrate brings the schema to the latest version.
func migrate(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("store: database schema v%d is newer than this build (v%d) — update promptgate", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
