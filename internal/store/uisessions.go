// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrNoSession is returned for an unknown or expired session.
var ErrNoSession = errors.New("no such session")

// Session is a signed-in browser. Only the SHA-256 of its token is
// stored, so the database alone can't be used to sign in.
type Session struct {
	User          string
	Created, Seen time.Time
}

// CreateSession stores a new session.
func (a *Accounts) CreateSession(ctx context.Context, tokenHash []byte, user string, now time.Time) error {
	_, err := a.db.ExecContext(ctx, `INSERT INTO ui_sessions (token_hash, user, created, seen) VALUES (?, ?, ?, ?)`,
		tokenHash, user, now.UnixMilli(), now.UnixMilli())
	return err
}

// GetSession returns a session or ErrNoSession.
func (a *Accounts) GetSession(ctx context.Context, tokenHash []byte) (Session, error) {
	var s Session
	var created, seen int64
	err := a.db.QueryRowContext(ctx, `SELECT user, created, seen FROM ui_sessions WHERE token_hash = ?`, tokenHash).
		Scan(&s.User, &created, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	s.Created, s.Seen = time.UnixMilli(created), time.UnixMilli(seen)
	return s, err
}

// TouchSession records activity.
func (a *Accounts) TouchSession(ctx context.Context, tokenHash []byte, now time.Time) error {
	_, err := a.db.ExecContext(ctx, `UPDATE ui_sessions SET seen = ? WHERE token_hash = ?`, now.UnixMilli(), tokenHash)
	return err
}

// DeleteSession ends one session.
func (a *Accounts) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := a.db.ExecContext(ctx, `DELETE FROM ui_sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// PruneSessions deletes sessions idle since before idleBefore or
// created before createdBefore.
func (a *Accounts) PruneSessions(ctx context.Context, idleBefore, createdBefore time.Time) error {
	_, err := a.db.ExecContext(ctx, `DELETE FROM ui_sessions WHERE seen < ? OR created < ?`,
		idleBefore.UnixMilli(), createdBefore.UnixMilli())
	return err
}

// AuditEntry is one line of the UI's audit trail.
type AuditEntry struct {
	ID     int64
	Time   time.Time
	User   string // "cli" for changes made with the promptgate command
	Action string // login, login_failed, logout, password, user_add, user_remove
	Detail string
	IP     string
}

// Audit appends an entry.
func (a *Accounts) Audit(ctx context.Context, e AuditEntry) error {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	_, err := a.db.ExecContext(ctx, `INSERT INTO ui_audit (ts, user, action, detail, ip) VALUES (?, ?, ?, ?, ?)`,
		e.Time.UnixMilli(), e.User, e.Action, e.Detail, e.IP)
	return err
}

// AuditLog returns the newest entries first.
func (a *Accounts) AuditLog(ctx context.Context, limit int) ([]AuditEntry, error) {
	return a.AuditPage(ctx, AuditFilter{}, limit)
}

// AuditFilter narrows AuditPage; zero values match everything.
type AuditFilter struct {
	User, Action string
	BeforeID     int64 // page back: entries older than this one
}

// AuditPage returns up to limit entries matching f, newest first.
func (a *Accounts) AuditPage(ctx context.Context, f AuditFilter, limit int) ([]AuditEntry, error) {
	q := `SELECT id, ts, user, action, detail, ip FROM ui_audit WHERE 1=1`
	var args []any
	if f.User != "" {
		q, args = q+` AND user = ?`, append(args, f.User)
	}
	if f.Action != "" {
		q, args = q+` AND action = ?`, append(args, f.Action)
	}
	if f.BeforeID > 0 {
		q, args = q+` AND id < ?`, append(args, f.BeforeID)
	}
	rows, err := a.db.QueryContext(ctx, q+` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var ts int64
		if err := rows.Scan(&e.ID, &ts, &e.User, &e.Action, &e.Detail, &e.IP); err != nil {
			return nil, err
		}
		e.Time = time.UnixMilli(ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditActions lists the actions recorded, for filtering.
func (a *Accounts) AuditActions(ctx context.Context) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT DISTINCT action FROM ui_audit ORDER BY action`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
