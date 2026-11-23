// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// TestEveryConnectionWaitsForLocks: busy_timeout must hold on each
// pooled connection, not only the first one.
func TestEveryConnectionWaitsForLocks(t *testing.T) {
	for _, ro := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "log.db")
		if w, err := open(path, false); err != nil {
			t.Fatal(err)
		} else {
			w.Close()
		}
		db, err := open(path, ro)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		var conns [3]int
		for i := range conns {
			c, err := db.Conn(ctx) // held, so each is a new connection
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := c.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&conns[i]); err != nil {
				t.Fatal(err)
			}
		}
		if conns != [3]int{5000, 5000, 5000} {
			t.Errorf("read-only %v: busy_timeout per connection = %v", ro, conns)
		}
		db.Close()
	}
}

// TestTransactionsDontFailOnAConcurrentWrite: a transaction that reads
// before it writes must not fail with SQLITE_BUSY because another
// process wrote in between — it holds the write lock from BEGIN, and
// the other writer waits.
func TestTransactionsDontFailOnAConcurrentWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.db")
	a, err := open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := a.Exec(`CREATE TABLE t (v INTEGER)`); err != nil {
		t.Fatal(err)
	}
	tx, err := a.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	other := make(chan error, 1)
	go func() {
		_, err := b.Exec(`INSERT INTO t VALUES (2)`)
		other <- err
	}()
	time.Sleep(50 * time.Millisecond) // the other writer is waiting for the lock
	if _, err := tx.Exec(`INSERT INTO t VALUES (1)`); err != nil {
		t.Fatalf("write after a read: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-other; err != nil {
		t.Fatalf("concurrent writer: %v", err)
	}
	if err := a.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil || n != 2 {
		t.Errorf("rows = %d, %v", n, err)
	}
}
