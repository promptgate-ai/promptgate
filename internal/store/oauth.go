// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Errors of the OAuth store.
var (
	ErrNoToken   = errors.New("not connected")
	ErrNoPending = errors.New("unknown or expired authorization request")
)

// Token states.
const (
	TokenConnected      = "connected"
	TokenNeedsReconnect = "needs_reconnect"
	// TokenRegistered: a client was registered, consent is still to come.
	TokenRegistered = "registered"
)

// OAuthToken is what PromptGate holds for one connection. Access,
// Refresh and Client are sealed; the store never sees them in clear.
type OAuthToken struct {
	Connection      string
	Access, Refresh []byte
	TokenType       string
	Scope           string
	ExpiresAt       time.Time // zero: the provider didn't say
	ObtainedAt      time.Time
	State           string // TokenConnected or TokenNeedsReconnect
	Error           string // why a reconnect is needed
	Client          []byte // a dynamically registered client, sealed
}

// OAuthPending is an authorization request waiting for its callback.
type OAuthPending struct {
	State      string // the plain state; stored only as its hash
	Connection string
	Verifier   []byte // the PKCE verifier, sealed
	Owner      string // who started it: a web UI session or a CLI nonce
	Redirect   string // the redirect_uri sent, needed again for the exchange
	ExpiresAt  time.Time
}

// OAuthStore keeps tokens and pending authorizations in the request
// log's database, with its own connection like Accounts.
type OAuthStore struct{ db *sql.DB }

// OpenOAuth opens (and creates or migrates) the database at path.
func OpenOAuth(path string) (*OAuthStore, error) {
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
	return &OAuthStore{db: db}, nil
}

// Close releases the connections.
func (s *OAuthStore) Close() error { return s.db.Close() }

const tokenColumns = `connection, access, refresh, token_type, scope, expires_at, obtained_at, state, error, client`

// Token returns a connection's token or ErrNoToken.
func (s *OAuthStore) Token(ctx context.Context, connection string) (OAuthToken, error) {
	t, err := scanToken(s.db.QueryRowContext(ctx, `SELECT `+tokenColumns+` FROM oauth_tokens WHERE connection = ?`, connection))
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthToken{}, ErrNoToken
	}
	return t, err
}

// Tokens lists every stored token, by connection.
func (s *OAuthStore) Tokens(ctx context.Context) ([]OAuthToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tokenColumns+` FROM oauth_tokens ORDER BY connection`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OAuthToken
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SaveToken stores a connection's token, replacing the previous one.
func (s *OAuthStore) SaveToken(ctx context.Context, t OAuthToken) error {
	if t.State == "" {
		t.State = TokenConnected
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO oauth_tokens (`+tokenColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.Connection, t.Access, t.Refresh, t.TokenType, t.Scope, unixMilli(t.ExpiresAt), unixMilli(t.ObtainedAt), t.State, t.Error, t.Client)
	return err
}

// MarkToken sets a connection's state, e.g. needs_reconnect after a
// refresh the provider refused.
func (s *OAuthStore) MarkToken(ctx context.Context, connection, state, errText string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE oauth_tokens SET state = ?, error = ? WHERE connection = ?`, state, errText, connection)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoToken
	}
	return nil
}

// LeaseToken lets holder renew a connection's token until the given
// time; false when another holder's lease hasn't run out.
func (s *OAuthStore) LeaseToken(ctx context.Context, connection, holder string, until, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO oauth_leases (connection, holder, until) VALUES (?, ?, ?)
		ON CONFLICT (connection) DO UPDATE SET holder = excluded.holder, until = excluded.until
		WHERE oauth_leases.until < ? OR oauth_leases.holder = excluded.holder`,
		connection, holder, until.UnixMilli(), now.UnixMilli())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ReleaseToken ends holder's lease on a connection.
func (s *OAuthStore) ReleaseToken(ctx context.Context, connection, holder string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM oauth_leases WHERE connection = ? AND holder = ?`, connection, holder)
	return err
}

// DeleteToken forgets a connection's token; unknown ones are fine.
func (s *OAuthStore) DeleteToken(ctx context.Context, connection string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE connection = ?`, connection)
	return err
}

// AddPending stores an authorization request and drops expired ones.
func (s *OAuthStore) AddPending(ctx context.Context, p OAuthPending) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM oauth_pending WHERE expires_at < ?`, time.Now().UnixMilli()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO oauth_pending (state_hash, connection, verifier, owner, redirect, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`, stateHash(p.State), p.Connection, p.Verifier, p.Owner, p.Redirect, p.ExpiresAt.UnixMilli())
	return err
}

// TakePending returns and deletes the request a callback's state names:
// each state works once. Expired requests are ErrNoPending.
func (s *OAuthStore) TakePending(ctx context.Context, state string) (OAuthPending, error) {
	p := OAuthPending{State: state}
	var expires int64
	err := s.db.QueryRowContext(ctx, `DELETE FROM oauth_pending WHERE state_hash = ?
		RETURNING connection, verifier, owner, redirect, expires_at`, stateHash(state)).
		Scan(&p.Connection, &p.Verifier, &p.Owner, &p.Redirect, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthPending{}, ErrNoPending
	}
	if err != nil {
		return OAuthPending{}, err
	}
	if p.ExpiresAt = time.UnixMilli(expires); time.Now().After(p.ExpiresAt) {
		return OAuthPending{}, ErrNoPending
	}
	return p, nil
}

func stateHash(state string) string {
	sum := sha256.Sum256([]byte(state))
	return hex.EncodeToString(sum[:])
}

func unixMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMilli(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func scanToken(row interface{ Scan(...any) error }) (OAuthToken, error) {
	var t OAuthToken
	var expires, obtained int64
	err := row.Scan(&t.Connection, &t.Access, &t.Refresh, &t.TokenType, &t.Scope, &expires, &obtained, &t.State, &t.Error, &t.Client)
	t.ExpiresAt, t.ObtainedAt = fromMilli(expires), fromMilli(obtained)
	return t, err
}
