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

// ErrNoUser is returned for an unknown web UI user.
var ErrNoUser = errors.New("no such user")

// Accounts keeps the web UI's users, sessions and audit trail in the
// request log's database. It has its own connection: logins never wait
// for a batch of request rows, and the CLI can manage users while the
// gateway runs (SQLite serialises the writes).
type Accounts struct{ db *sql.DB }

// User is a web UI account.
type User struct {
	Name       string
	Hash       string
	MustChange bool
	Created    time.Time
	LastLogin  time.Time // zero before the first login
}

// OpenAccounts opens (and creates or migrates) the database at path.
func OpenAccounts(path string) (*Accounts, error) {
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
	return &Accounts{db: db}, nil
}

// Close releases the connections.
func (a *Accounts) Close() error { return a.db.Close() }

// CountUsers returns how many users exist.
func (a *Accounts) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ui_users`).Scan(&n)
	return n, err
}

// AddUser creates a user; it fails when the name is taken.
func (a *Accounts) AddUser(ctx context.Context, name, hash string, mustChange bool) error {
	_, err := a.db.ExecContext(ctx, `INSERT INTO ui_users (name, hash, must_change, created) VALUES (?, ?, ?, ?)`,
		name, hash, mustChange, time.Now().UnixMilli())
	return err
}

// GetUser returns a user or ErrNoUser.
func (a *Accounts) GetUser(ctx context.Context, name string) (User, error) {
	row := a.db.QueryRowContext(ctx, `SELECT name, hash, must_change, created, last_login FROM ui_users WHERE name = ?`, name)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNoUser
	}
	return u, err
}

// Users lists all users by name.
func (a *Accounts) Users(ctx context.Context) ([]User, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT name, hash, must_change, created, last_login FROM ui_users ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func scanUser(s interface{ Scan(...any) error }) (User, error) {
	var u User
	var created, last int64
	if err := s.Scan(&u.Name, &u.Hash, &u.MustChange, &created, &last); err != nil {
		return User{}, err
	}
	u.Created = time.UnixMilli(created)
	if last > 0 {
		u.LastLogin = time.UnixMilli(last)
	}
	return u, nil
}

// SetPassword replaces a user's hash and ends all their sessions.
func (a *Accounts) SetPassword(ctx context.Context, name, hash string, mustChange bool) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE ui_users SET hash = ?, must_change = ? WHERE name = ?`, hash, mustChange, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoUser
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ui_sessions WHERE user = ?`, name); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveUser deletes a user and their sessions.
func (a *Accounts) RemoveUser(ctx context.Context, name string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM ui_users WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoUser
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ui_sessions WHERE user = ?`, name); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordLogin stamps a user's last login.
func (a *Accounts) RecordLogin(ctx context.Context, name string, at time.Time) error {
	_, err := a.db.ExecContext(ctx, `UPDATE ui_users SET last_login = ? WHERE name = ?`, at.UnixMilli(), name)
	return err
}
