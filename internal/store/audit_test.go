// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var auditKey = []byte("0123456789abcdef0123456789abcdef")

func same(a string) string { return a }

func openAuditStore(t *testing.T) (*AuditStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pg.db")
	s, err := OpenAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func appendN(t *testing.T, s *AuditStore, n int) {
	t.Helper()
	for i := range n {
		if _, err := s.Append(context.Background(), auditKey, same, AuditRow{Actor: "ui:admin", Action: "key.created",
			Detail: "k" + strconv.Itoa(i), IP: "127.0.0.1", Time: time.Now().Add(time.Duration(i) * time.Millisecond)}); err != nil {
			t.Fatal(err)
		}
	}
}

func verify(t *testing.T, s *AuditStore) AuditCheck {
	t.Helper()
	c, err := s.VerifyAudit(context.Background(), auditKey)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAuditChain(t *testing.T) {
	s, _ := openAuditStore(t)
	ctx := context.Background()
	if c := verify(t, s); !c.OK() || c.Entries != 0 {
		t.Fatalf("empty: %+v", c)
	}
	appendN(t, s, 5)
	c := verify(t, s)
	if !c.OK() || c.Entries != 5 || c.First != 1 || c.Last != 5 || len(c.Head) != 32 {
		t.Fatalf("five: %+v", c)
	}
	if _, err := s.Append(ctx, nil, same, AuditRow{Action: "x"}); err == nil {
		t.Fatal("appended without a key")
	}
	if c, _ := s.VerifyAudit(ctx, []byte("another key, 32 bytes long......")); c.OK() || c.BrokenAt != 1 {
		t.Fatalf("wrong key: %+v", c)
	}
	page, _ := s.AuditPage(ctx, AuditFilter{Action: "key.*", BeforeSeq: 5}, 2)
	if len(page) != 2 || page[0].Seq != 4 || page[0].Actor != "ui:admin" {
		t.Fatalf("page: %+v", page)
	}
}

func TestAuditTamper(t *testing.T) {
	for name, c := range map[string]struct {
		sql string
		at  int64
	}{
		"edit":          {`UPDATE audit SET detail = 'nothing to see' WHERE seq = 3`, 3},
		"edit time":     {`UPDATE audit SET ts = ts - 86400000 WHERE seq = 2`, 2},
		"delete middle": {`DELETE FROM audit WHERE seq = 3`, 3},
		"delete first":  {`DELETE FROM audit WHERE seq = 1`, 2},
		"reorder":       {`UPDATE audit SET seq = 100 WHERE seq = 2; UPDATE audit SET seq = 2 WHERE seq = 4; UPDATE audit SET seq = 4 WHERE seq = 100`, 2},
		"insert":        {`INSERT INTO audit (seq, ts, actor, action) VALUES (6, 0, 'ui:eve', 'key.created')`, 6},
		"unsign":        {`UPDATE audit SET mac = NULL WHERE seq = 4`, 4},
		"fake legacy":   {`UPDATE audit SET legacy = 1 WHERE seq = 2`, 2},
		"fake prune":    {`DELETE FROM audit WHERE seq <= 2; INSERT INTO audit (seq, ts, actor, action, detail) VALUES (6, 0, 'gateway', 'audit.pruned', '{"through":2,"mac":"00"}')`, 3},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := openAuditStore(t)
			appendN(t, s, 5)
			if _, err := s.db.Exec(c.sql); err != nil {
				t.Fatal(err)
			}
			if got := verify(t, s); got.OK() || got.BrokenAt != c.at {
				t.Fatalf("got %+v, want broken at %d", got, c.at)
			}
		})
	}
}

func TestAuditLegacyAnchored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pg.db")
	db, err := open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 15 { // a v0.8 database: schema v15 with web UI audit entries
		if _, err := db.Exec(migrations[i]); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 15;
		INSERT INTO ui_audit (ts, user, action, detail, ip) VALUES (1000, 'admin', 'login', '', '10.0.0.1');
		INSERT INTO ui_audit (ts, user, action, detail, ip) VALUES (2000, 'mcp:ci', 'mcp_key_create', 'bot', '');
		INSERT INTO ui_audit (ts, user, action, detail, ip) VALUES (3000, 'cli', 'user_add', 'bob', '');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := OpenAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if c := verify(t, s); !c.OK() || c.Unanchored != 3 || c.Legacy != 3 {
		t.Fatalf("before the first write: %+v", c)
	}
	canon := func(a string) string {
		return map[string]string{"login": "auth.login", "mcp_key_create": "key.created", "user_add": "user.created"}[a]
	}
	if _, err := s.Append(context.Background(), auditKey, canon, AuditRow{Actor: "ui:admin", Action: "config.changed"}); err != nil {
		t.Fatal(err)
	}
	c := verify(t, s)
	if !c.OK() || c.Unanchored != 0 || c.Legacy != 3 || c.Entries != 4 {
		t.Fatalf("anchored: %+v", c)
	}
	rows, _ := s.AuditPage(context.Background(), AuditFilter{}, 10)
	if rows[3].Actor != "ui:admin" || rows[3].Action != "auth.login" || rows[2].Actor != "mcp:ci" ||
		rows[2].Action != "key.created" || rows[1].Actor != "cli" || !rows[1].Legacy || rows[0].Legacy {
		t.Fatalf("rows %+v", rows)
	}
	// Once anchored, an unsigned "legacy" entry can't be slipped in.
	if _, err := s.db.Exec(`INSERT INTO audit (seq, ts, actor, action, legacy) VALUES (5, 0, 'admin', 'login', 1)`); err != nil {
		t.Fatal(err)
	}
	if c := verify(t, s); c.OK() || c.BrokenAt != 5 {
		t.Fatalf("late legacy entry: %+v", c)
	}
}

func TestAuditPrune(t *testing.T) {
	s, _ := openAuditStore(t)
	ctx := context.Background()
	old := time.Now().Add(-48 * time.Hour)
	for i := range 4 {
		_, _ = s.Append(ctx, auditKey, same, AuditRow{Actor: "cli", Action: "key.created", Time: old.Add(time.Duration(i) * time.Second)})
	}
	appendN(t, s, 2)
	row, n, err := s.PruneAudit(ctx, auditKey, same, time.Now().Add(-24*time.Hour), "gateway")
	if err != nil || n != 4 || row.Action != AuditPrunedAction || row.Seq != 7 {
		t.Fatalf("prune: %+v %d %v", row, n, err)
	}
	if !strings.Contains(PrunedSummary(row.Detail), "up to #4") {
		t.Errorf("summary %q", PrunedSummary(row.Detail))
	}
	c := verify(t, s)
	if !c.OK() || c.First != 5 || c.PrunedTo != 4 || c.Entries != 3 {
		t.Fatalf("after prune: %+v", c)
	}
	appendN(t, s, 1)
	if c := verify(t, s); !c.OK() || c.Last != 8 {
		t.Fatalf("append after prune: %+v", c)
	}
	if _, n, _ := s.PruneAudit(ctx, auditKey, same, time.Now().Add(-24*time.Hour), "gateway"); n != 0 {
		t.Fatalf("pruned again: %d", n)
	}
	// Everything old: the newest entry is kept, the chain stays checkable.
	if _, n, _ := s.PruneAudit(ctx, auditKey, same, time.Now().Add(time.Hour), "gateway"); n != 3 {
		t.Fatalf("prune all: %d", n)
	}
	if c := verify(t, s); !c.OK() || c.Entries != 2 {
		t.Fatalf("after pruning all: %+v", c)
	}
}

// Two writers on the same database — the gateway and a CLI command —
// never fork the chain.
func TestAuditConcurrentWriters(t *testing.T) {
	a, path := openAuditStore(t)
	b, err := OpenAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var wg sync.WaitGroup
	for _, s := range []*AuditStore{a, b, a, b} {
		wg.Go(func() { appendN(t, s, 10) })
	}
	wg.Wait()
	if c := verify(t, a); !c.OK() || c.Entries != 40 {
		t.Fatalf("%+v", c)
	}
}
