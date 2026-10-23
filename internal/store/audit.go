// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AuditRow is one entry of the audit trail.
type AuditRow struct {
	Seq    int64
	Time   time.Time
	Actor  string // "ui:<user>", "cli", "mcp:<key>", "gateway"
	Action string // the catalogue's name, e.g. key.created (older rows may differ until signed)
	Detail string
	IP     string
	// Legacy marks an entry written before the chain existed; it was
	// signed when the chain started.
	Legacy    bool
	Prev, MAC []byte
}

// AuditStore keeps the audit trail. It has its own single connection:
// appending reads the last entry and writes the next in one immediate
// transaction, so the gateway and a CLI command never fork the chain.
type AuditStore struct {
	db *sql.DB
	mu sync.Mutex // one append at a time in this process
}

// OpenAudit opens (and creates or migrates) the database at path.
func OpenAudit(path string) (*AuditStore, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := open(path, false)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // the pragmas (busy_timeout) hold for every use
	if err := migrate(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	return &AuditStore{db: db}, nil
}

// Close releases the connection.
func (s *AuditStore) Close() error { return s.db.Close() }

// immediate runs fn in a transaction that holds SQLite's write lock from
// the start, so no other process appends between its read and its write.
func (s *AuditStore) immediate(ctx context.Context, fn func(*sql.Conn) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	if err := fn(conn); err != nil {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		return err
	}
	_, err = conn.ExecContext(ctx, `COMMIT`)
	return err
}

// Append signs e with key and adds it after the last entry; Seq, Prev
// and MAC are set on the returned row. Entries from before the chain are
// signed first, their actions renamed by canon.
func (s *AuditStore) Append(ctx context.Context, key []byte, canon func(string) string, e AuditRow) (AuditRow, error) {
	if len(key) == 0 {
		return e, errors.New("audit: no signing key")
	}
	err := s.immediate(ctx, func(c *sql.Conn) error {
		if err := anchor(ctx, c, key, canon); err != nil {
			return err
		}
		var err error
		e, err = appendRow(ctx, c, key, e)
		return err
	})
	return e, err
}

// appendRow signs and inserts e after the last entry.
func appendRow(ctx context.Context, c *sql.Conn, key []byte, e AuditRow) (AuditRow, error) {
	var last sql.NullInt64
	var prev []byte
	err := c.QueryRowContext(ctx, `SELECT seq, mac FROM audit ORDER BY seq DESC LIMIT 1`).Scan(&last, &prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return e, err
	}
	e.Seq, e.Prev = last.Int64+1, prev
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	e.Time = time.UnixMilli(e.Time.UnixMilli())
	e.MAC = AuditMAC(key, e)
	_, err = c.ExecContext(ctx, `INSERT INTO audit (seq, ts, actor, action, detail, ip, legacy, prev, mac)
		VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)`, e.Seq, e.Time.UnixMilli(), e.Actor, e.Action, e.Detail, e.IP, e.Prev, e.MAC)
	return e, err
}

// Anchor signs the entries carried over from before the chain, if any
// are still unsigned.
func (s *AuditStore) Anchor(ctx context.Context, key []byte, canon func(string) string) error {
	return s.immediate(ctx, func(c *sql.Conn) error { return anchor(ctx, c, key, canon) })
}

// Unanchored reports entries from before the chain that are not signed
// yet.
func (s *AuditStore) Unanchored(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit WHERE legacy = 1 AND mac IS NULL)
		AND NOT EXISTS (SELECT 1 FROM audit WHERE mac IS NOT NULL)`).Scan(&n)
	return n == 1, err
}

// anchor signs the entries carried over from before the chain, once, in
// order. Only legacy entries at the start qualify: an unsigned entry
// after a signed one is tampering, and stays unsigned for Verify.
func anchor(ctx context.Context, c *sql.Conn, key []byte, canon func(string) string) error {
	var signed int
	if err := c.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit WHERE mac IS NOT NULL)`).Scan(&signed); err != nil || signed == 1 {
		return err
	}
	rows, err := c.QueryContext(ctx, `SELECT seq, ts, actor, action, detail, ip FROM audit WHERE legacy = 1 ORDER BY seq`)
	if err != nil {
		return err
	}
	var todo []AuditRow
	for rows.Next() {
		var r AuditRow
		var ts int64
		if err := rows.Scan(&r.Seq, &ts, &r.Actor, &r.Action, &r.Detail, &r.IP); err != nil {
			rows.Close()
			return err
		}
		r.Time, r.Legacy = time.UnixMilli(ts), true
		todo = append(todo, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var prev []byte
	for _, r := range todo {
		r.Action, r.Actor, r.Prev = canon(r.Action), LegacyActor(r.Actor), prev
		r.MAC = AuditMAC(key, r)
		if _, err := c.ExecContext(ctx, `UPDATE audit SET action = ?, actor = ?, prev = ?, mac = ? WHERE seq = ?`,
			r.Action, r.Actor, r.Prev, r.MAC, r.Seq); err != nil {
			return err
		}
		prev = r.MAC
	}
	return nil
}

// LegacyActor names the actor of a pre-chain entry the way new entries
// do: web UI users were stored by bare name.
func LegacyActor(user string) string {
	switch {
	case user == "cli" || user == "gateway" || len(user) > 4 && user[:4] == "mcp:":
		return user
	}
	return "ui:" + user
}

// AuditMAC signs an entry: HMAC-SHA256 over the previous MAC and every
// field, each length-prefixed so no two entries encode alike.
func AuditMAC(key []byte, e AuditRow) []byte {
	h := hmac.New(sha256.New, key)
	var n [8]byte
	field := func(b []byte) {
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	field(e.Prev)
	binary.BigEndian.PutUint64(n[:], uint64(e.Seq))
	h.Write(n[:])
	binary.BigEndian.PutUint64(n[:], uint64(e.Time.UnixMilli()))
	h.Write(n[:])
	for _, s := range []string{e.Actor, e.Action, e.Detail, e.IP} {
		field([]byte(s))
	}
	if e.Legacy {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	return h.Sum(nil)
}
