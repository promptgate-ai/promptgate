// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// AuditFilter narrows reads; zero values match everything.
type AuditFilter struct {
	Actor string
	// Action is an action, or a prefix ending in ".*" (key.*).
	Action       string
	Since, Until time.Time
	BeforeSeq    int64 // page back: entries older than this one
	AfterSeq     int64 // follow: entries newer than this one
}

func (f AuditFilter) where() (string, []any) {
	q, args := ` WHERE 1=1`, []any(nil)
	if f.Actor != "" {
		q, args = q+` AND actor = ?`, append(args, f.Actor)
	}
	if p, ok := strings.CutSuffix(f.Action, ".*"); ok {
		q, args = q+` AND substr(action, 1, ?) = ?`, append(args, len(p)+1, p+".")
	} else if f.Action != "" && f.Action != "*" {
		q, args = q+` AND action = ?`, append(args, f.Action)
	}
	if !f.Since.IsZero() {
		q, args = q+` AND ts >= ?`, append(args, f.Since.UnixMilli())
	}
	if !f.Until.IsZero() {
		q, args = q+` AND ts < ?`, append(args, f.Until.UnixMilli())
	}
	if f.AfterSeq > 0 {
		q, args = q+` AND seq > ?`, append(args, f.AfterSeq)
	}
	if f.BeforeSeq > 0 {
		q, args = q+` AND seq < ?`, append(args, f.BeforeSeq)
	}
	return q, args
}

const auditColumns = `SELECT seq, ts, actor, action, detail, ip, legacy, prev, mac FROM audit`

// AuditPage returns up to limit entries matching f, newest first.
func (s *AuditStore) AuditPage(ctx context.Context, f AuditFilter, limit int) ([]AuditRow, error) {
	where, args := f.where()
	rows, err := s.db.QueryContext(ctx, auditColumns+where+` ORDER BY seq DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditRow
	for rows.Next() {
		r, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EachAudit calls fn with every entry matching f, oldest first, without
// holding them all in memory.
func (s *AuditStore) EachAudit(ctx context.Context, f AuditFilter, fn func(AuditRow) error) error {
	where, args := f.where()
	rows, err := s.db.QueryContext(ctx, auditColumns+where+` ORDER BY seq`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanAudit(rows)
		if err != nil {
			return err
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// LastAuditSeq returns the newest entry's number, 0 for none.
func (s *AuditStore) LastAuditSeq(ctx context.Context) (int64, error) {
	var seq sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM audit`).Scan(&seq)
	return seq.Int64, err
}

// AuditActions lists the actions that occur, for filters.
func (s *AuditStore) AuditActions(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT action FROM audit ORDER BY action`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func scanAudit(rows *sql.Rows) (AuditRow, error) {
	var r AuditRow
	var ts int64
	if err := rows.Scan(&r.Seq, &ts, &r.Actor, &r.Action, &r.Detail, &r.IP, &r.Legacy, &r.Prev, &r.MAC); err != nil {
		return r, err
	}
	r.Time = time.UnixMilli(ts)
	return r, nil
}
