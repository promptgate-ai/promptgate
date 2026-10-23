// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"bytes"
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// AuditPrunedAction is the action of the entry Prune leaves behind; its
// detail names the last deleted entry and its MAC.
const AuditPrunedAction = "audit.pruned"

// AuditCheck is what VerifyAudit found.
type AuditCheck struct {
	Entries     int   // entries read
	First, Last int64 // their sequence numbers
	Head        []byte
	Legacy      int // entries from before the chain (signed when it started)
	Unanchored  int // legacy entries not yet signed: nothing was written since the upgrade
	PrunedTo    int64
	// BrokenAt is the first entry that doesn't verify, 0 when all do;
	// Problem says why.
	BrokenAt int64
	Problem  string
}

// OK reports a chain without problems.
func (c AuditCheck) OK() bool { return c.BrokenAt == 0 && c.Problem == "" }

// prunedMark is the detail of an audit.pruned entry.
type prunedMark struct {
	Through int64  `json:"through"`
	MAC     string `json:"mac"`
}

// VerifyAudit walks the chain from its first entry and reports the
// first one that was edited, deleted, inserted or moved.
func (s *AuditStore) VerifyAudit(ctx context.Context, key []byte) (AuditCheck, error) {
	var c AuditCheck
	mark, err := s.lastPruned(ctx)
	if err != nil {
		return c, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq, ts, actor, action, detail, ip, legacy, prev, mac FROM audit ORDER BY seq`)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	var want []byte // the MAC the next entry must name as prev
	for rows.Next() {
		r, err := scanAudit(rows)
		if err != nil {
			return c, err
		}
		c.Entries++
		if r.Legacy {
			c.Legacy++
		}
		if c.Entries == 1 {
			c.First = r.Seq
			if r.Seq > 1 { // older entries were pruned: the mark must say so
				if mark == nil || mark.Through != r.Seq-1 {
					return c.broken(r.Seq, "entries before it are missing and no audit.pruned entry accounts for them"), rows.Err()
				}
				c.PrunedTo = mark.Through
				want, _ = hex.DecodeString(mark.MAC)
			}
		} else if r.Seq != c.Last+1 {
			return c.broken(c.Last+1, "entry missing"), rows.Err()
		}
		c.Last = r.Seq
		if r.MAC == nil {
			if r.Legacy && c.Entries == c.Legacy && c.First == 1 {
				c.Unanchored++ // the upgrade's entries before anything was written
				continue
			}
			return c.broken(r.Seq, "entry is not signed"), rows.Err()
		}
		if c.Unanchored > 0 {
			return c.broken(r.Seq, "signed entry after unsigned ones"), rows.Err()
		}
		if !bytes.Equal(r.Prev, want) {
			return c.broken(r.Seq, "chain broken: the entry before it was changed, deleted or moved"), rows.Err()
		}
		if !hmac.Equal(r.MAC, AuditMAC(key, r)) {
			return c.broken(r.Seq, "entry was changed (or the secret key is not the one that signed it)"), rows.Err()
		}
		want, c.Head = r.MAC, r.MAC
	}
	return c, rows.Err()
}

func (c AuditCheck) broken(seq int64, why string) AuditCheck {
	c.BrokenAt, c.Problem = seq, why
	return c
}

// lastPruned reads the newest audit.pruned mark; nil when there is none.
func (s *AuditStore) lastPruned(ctx context.Context) (*prunedMark, error) {
	var detail string
	err := s.db.QueryRowContext(ctx, `SELECT detail FROM audit WHERE action = ? ORDER BY seq DESC LIMIT 1`,
		AuditPrunedAction).Scan(&detail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m prunedMark
	if json.Unmarshal([]byte(detail), &m) != nil {
		return nil, nil // not a mark Verify can use: it reports the gap
	}
	return &m, nil
}

// PruneAudit deletes entries older than before, keeping at least the
// newest one, and appends an audit.pruned entry by actor that names the
// last deleted entry and its MAC, so the chain still verifies. It
// returns the appended entry, or a zero row when nothing was old enough.
func (s *AuditStore) PruneAudit(ctx context.Context, key []byte, canon func(string) string, before time.Time, actor string) (AuditRow, int64, error) {
	var out AuditRow
	var n int64
	err := s.immediate(ctx, func(c *sql.Conn) error {
		if err := anchor(ctx, c, key, canon); err != nil {
			return err
		}
		var through sql.NullInt64
		var mac []byte
		err := c.QueryRowContext(ctx, `SELECT seq, mac FROM audit
			WHERE ts < ? AND seq < (SELECT MAX(seq) FROM audit) ORDER BY seq DESC LIMIT 1`,
			before.UnixMilli()).Scan(&through, &mac)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		res, err := c.ExecContext(ctx, `DELETE FROM audit WHERE seq <= ?`, through.Int64)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		detail, _ := json.Marshal(prunedMark{Through: through.Int64, MAC: hex.EncodeToString(mac)})
		out, err = appendRow(ctx, c, key, AuditRow{Time: time.Now(), Actor: actor, Action: AuditPrunedAction,
			Detail: string(detail)})
		return err
	})
	return out, n, err
}

// PrunedSummary renders an audit.pruned detail for people.
func PrunedSummary(detail string) string {
	var m prunedMark
	if json.Unmarshal([]byte(detail), &m) != nil {
		return detail
	}
	return "entries up to #" + strconv.FormatInt(m.Through, 10) + " deleted (audit.retention)"
}
