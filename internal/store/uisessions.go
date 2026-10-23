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
