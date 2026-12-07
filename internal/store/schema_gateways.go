// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

// gatewayMigrations are v13 onwards: the MCP gateway, the API Gateway,
// OAuth connections, webhooks and the encrypted request content.
var gatewayMigrations = []string{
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

	// v15: OAuth connections. Tokens are sealed by the caller (secretbox)
	// before they get here; a pending authorization is found by the
	// SHA-256 of its state, so the table never holds a usable state.
	`CREATE TABLE oauth_tokens (
		connection  TEXT    PRIMARY KEY,
		access      BLOB,
		refresh     BLOB,
		token_type  TEXT    NOT NULL DEFAULT '',
		scope       TEXT    NOT NULL DEFAULT '',
		expires_at  INTEGER NOT NULL DEFAULT 0,    -- unix ms; 0: unknown
		obtained_at INTEGER NOT NULL DEFAULT 0,
		state       TEXT    NOT NULL DEFAULT 'connected',
		error       TEXT    NOT NULL DEFAULT '',
		client      BLOB                           -- a dynamically registered client
	) WITHOUT ROWID;
	CREATE TABLE oauth_pending (
		state_hash  TEXT    PRIMARY KEY,
		connection  TEXT    NOT NULL,
		verifier    BLOB,
		owner       TEXT    NOT NULL,
		redirect    TEXT    NOT NULL,
		expires_at  INTEGER NOT NULL
	) WITHOUT ROWID;`,

	// v16: the audit trail as a hash chain. Every entry carries the MAC
	// of the one before and its own (HMAC-SHA256 with a key derived from
	// the secret key), so an edited, deleted or reordered entry shows.
	// The web UI's entries move over unsigned (legacy); the first entry
	// written after the upgrade signs them in order.
	`CREATE TABLE audit (
		seq    INTEGER PRIMARY KEY,
		ts     INTEGER NOT NULL,                  -- unix ms
		actor  TEXT    NOT NULL,
		action TEXT    NOT NULL,
		detail TEXT    NOT NULL DEFAULT '',
		ip     TEXT    NOT NULL DEFAULT '',
		legacy INTEGER NOT NULL DEFAULT 0,
		prev   BLOB,
		mac    BLOB
	);
	CREATE INDEX audit_ts ON audit (ts);
	INSERT INTO audit (ts, actor, action, detail, ip, legacy)
		SELECT ts, user, action, detail, ip, 1 FROM ui_audit ORDER BY id;
	DROP TABLE ui_audit;`,

	// v17: the webhook delivery queue. One row per webhook and event,
	// durable across restarts; the event id is the webhook-id, the same
	// on every attempt, so receivers can drop repeats.
	`CREATE TABLE webhook_deliveries (
		id          INTEGER PRIMARY KEY,
		hook        TEXT    NOT NULL,
		event_id    TEXT    NOT NULL,
		event_type  TEXT    NOT NULL,
		payload     BLOB    NOT NULL,             -- the JSON body, as signed
		state       TEXT    NOT NULL DEFAULT 'pending',
		attempts    INTEGER NOT NULL DEFAULT 0,
		created     INTEGER NOT NULL,             -- unix ms
		next_at     INTEGER NOT NULL,             -- unix ms of the next attempt
		done_at     INTEGER NOT NULL DEFAULT 0,
		last_status INTEGER NOT NULL DEFAULT 0,
		last_error  TEXT    NOT NULL DEFAULT '',
		response    TEXT    NOT NULL DEFAULT '',  -- the receiver's answer, cut at 2 KB
		duration_ms INTEGER NOT NULL DEFAULT 0,
		UNIQUE (hook, event_id)
	);
	CREATE INDEX webhook_due ON webhook_deliveries (state, hook, id);
	CREATE INDEX webhook_created ON webhook_deliveries (created);`,

	// v18: request and response bodies compressed and encrypted
	// (secretbox); 0 marks rows stored as sent.
	`ALTER TABLE requests ADD COLUMN sealed INTEGER NOT NULL DEFAULT 0;`,

	// v19: the rows still to seal, so finding them at every start reads
	// only those, not the whole log.
	`CREATE INDEX requests_plain ON requests (id)
		WHERE sealed = 0 AND (request_body IS NOT NULL OR response_body IS NOT NULL);`,

	// v20: one renewal of an OAuth token at a time across processes (the
	// gateway and a CLI command): a refresh token used twice can make a
	// provider that rotates them revoke the connection.
	`CREATE TABLE oauth_leases (
		connection TEXT    PRIMARY KEY,
		holder     TEXT    NOT NULL,
		until      INTEGER NOT NULL                -- unix ms
	) WITHOUT ROWID;`,

	// v21: MCP tool pins - each tool definition as first seen (and as
	// last accepted), and a changed one waiting to be accepted.
	`CREATE TABLE mcp_pins (
		server       TEXT    NOT NULL,
		tool         TEXT    NOT NULL,
		hash         TEXT    NOT NULL,             -- sha256 of the accepted definition
		definition   BLOB    NOT NULL,
		seen         INTEGER NOT NULL,             -- unix ms, first seen
		accepted     INTEGER NOT NULL DEFAULT 0,   -- unix ms of the last accept, 0: as first seen
		accepted_by  TEXT    NOT NULL DEFAULT '',
		pending      TEXT    NOT NULL DEFAULT '',  -- sha256 of a changed definition
		pending_def  BLOB,
		pending_at   INTEGER NOT NULL DEFAULT 0,   -- unix ms the change was seen
		PRIMARY KEY (server, tool)
	) WITHOUT ROWID;`,
}
