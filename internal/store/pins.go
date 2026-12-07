// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Pin is one MCP tool's definition as accepted, and a change to it that
// waits for a person (Pending != "").
type Pin struct {
	Server, Tool string
	Hash         string // sha256 of the accepted definition
	Definition   []byte
	Seen         time.Time
	Accepted     time.Time // zero: accepted as first seen
	AcceptedBy   string
	Pending      string // sha256 of the changed definition, "" if none
	PendingDef   []byte
	PendingAt    time.Time
}

// PinStore keeps MCP tool pins in the request log's database, with its
// own connection like OAuthStore.
type PinStore struct{ db *sql.DB }

// OpenPins opens (and creates or migrates) the database at path.
func OpenPins(path string) (*PinStore, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := open(path, false)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	if err := migrate(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	return &PinStore{db: db}, nil
}

// Close releases the connections.
func (s *PinStore) Close() error { return s.db.Close() }

const pinColumns = `server, tool, hash, definition, seen, accepted, accepted_by, pending, pending_def, pending_at`

// Pins lists every pin, by server and tool; server "" means all servers.
func (s *PinStore) Pins(ctx context.Context, server string) ([]Pin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+pinColumns+` FROM mcp_pins WHERE ? = '' OR server = ? ORDER BY server, tool`, server, server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pin
	for rows.Next() {
		var p Pin
		var seen, accepted, pendingAt int64
		if err := rows.Scan(&p.Server, &p.Tool, &p.Hash, &p.Definition, &seen, &accepted, &p.AcceptedBy, &p.Pending, &p.PendingDef, &pendingAt); err != nil {
			return nil, err
		}
		p.Seen, p.Accepted, p.PendingAt = fromMilli(seen), fromMilli(accepted), fromMilli(pendingAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Trust records a tool seen for the first time with its definition; a
// tool already pinned is left as it is. It reports whether it recorded.
func (s *PinStore) Trust(ctx context.Context, server, tool, hash string, def []byte, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO mcp_pins (server, tool, hash, definition, seen) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (server, tool) DO NOTHING`, server, tool, hash, def, unixMilli(now))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Change records a changed definition of a pinned tool as pending. It
// reports whether that is news: false when the same change is already
// pending.
func (s *PinStore) Change(ctx context.Context, server, tool, hash string, def []byte, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE mcp_pins SET pending = ?, pending_def = ?, pending_at = ?
		WHERE server = ? AND tool = ? AND hash <> ? AND pending <> ?`, hash, def, unixMilli(now), server, tool, hash, hash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Clear drops a pending change that went away: the server serves the
// accepted definition again.
func (s *PinStore) Clear(ctx context.Context, server, tool string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mcp_pins SET pending = '', pending_def = NULL, pending_at = 0
		WHERE server = ? AND tool = ? AND pending <> ''`, server, tool)
	return err
}

// ErrNothingPending is returned by Accept when no change waits.
var ErrNothingPending = errors.New("no changed definition is waiting to be accepted")

// Accept makes the pending definitions the accepted ones: of one tool,
// or (tool "") of every tool of the server. It returns the tools it
// accepted.
func (s *PinStore) Accept(ctx context.Context, server, tool, by string, now time.Time) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT tool FROM mcp_pins WHERE server = ? AND (? = '' OR tool = ?) AND pending <> '' ORDER BY tool`, server, tool, tool)
	if err != nil {
		return nil, err
	}
	var tools []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return nil, err
		}
		tools = append(tools, t)
	}
	rows.Close()
	if len(tools) == 0 {
		return nil, ErrNothingPending
	}
	if _, err := tx.ExecContext(ctx, `UPDATE mcp_pins SET hash = pending, definition = pending_def, accepted = ?, accepted_by = ?,
		pending = '', pending_def = NULL, pending_at = 0 WHERE server = ? AND (? = '' OR tool = ?) AND pending <> ''`,
		unixMilli(now), by, server, tool, tool); err != nil {
		return nil, err
	}
	return tools, tx.Commit()
}

// Forget drops the pins of a server (tool "") or one tool, so they are
// pinned afresh when next seen.
func (s *PinStore) Forget(ctx context.Context, server, tool string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mcp_pins WHERE server = ? AND (? = '' OR tool = ?)`, server, tool, tool)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
