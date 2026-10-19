// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

// Options tunes the writer.
type Options struct {
	QueueSize  int           // events buffered before new ones are dropped
	BatchSize  int           // rows per transaction
	FlushEvery time.Duration // max delay before a partial batch is written
	Retention  time.Duration // rows older than this are pruned (0 keeps all)
	// StatsRetention is the same for the per-minute rollups (0 keeps all).
	StatsRetention time.Duration
	// Location sets where per-user days start (budgets.timezone); UTC
	// when nil.
	Location *time.Location
	// Cost prices an event; ok is false when the model has no price.
	Cost func(event.Event) (usd float64, ok bool)
	Log  *slog.Logger
}

func (o *Options) defaults() {
	if o.QueueSize <= 0 {
		o.QueueSize = 65536
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 512
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = 100 * time.Millisecond
	}
	if o.Location == nil {
		o.Location = time.UTC
	}
	if o.Cost == nil {
		o.Cost = func(event.Event) (float64, bool) { return 0, false }
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
}

// Writer is the single owner of the database's write side.
type Writer struct {
	db      *sql.DB
	opts    Options
	queue   chan event.Event
	dropped atomic.Int64
	written atomic.Int64
	// reported/lastReport are owned by the writer goroutine.
	reported   int64
	lastReport time.Time
	agg        *rollups
	users      userDays // per batch
	done       chan struct{}
	once       sync.Once
}

// Open creates or migrates the database at path and starts the writer.
func Open(path string, opts Options) (*Writer, error) {
	opts.defaults()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := open(path, false)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // exactly one writer connection
	if err := migrate(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	w := &Writer{db: db, opts: opts, queue: make(chan event.Event, opts.QueueSize), done: make(chan struct{}), agg: newRollups(), users: userDays{}}
	go w.loop()
	return w, nil
}

// Observe enqueues an event; it never blocks. When the queue is full the
// event is dropped and counted — request latency always wins.
func (w *Writer) Observe(e event.Event) {
	select {
	case w.queue <- e:
	default:
		w.dropped.Add(1)
	}
}

// Dropped and Written report counters for metrics and tests.
func (w *Writer) Dropped() int64 { return w.dropped.Load() }
func (w *Writer) Written() int64 { return w.written.Load() }

// Close flushes everything queued and closes the database.
func (w *Writer) Close() error {
	w.once.Do(func() { close(w.queue) })
	<-w.done
	return w.db.Close()
}

func (w *Writer) loop() {
	defer close(w.done)
	batch := make([]event.Event, 0, w.opts.BatchSize)
	tick := time.NewTicker(w.opts.FlushEvery)
	defer tick.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	w.prune()
	for {
		select {
		case e, ok := <-w.queue:
			if !ok {
				w.flush(batch)
				w.reportDrops(true)
				return
			}
			if batch = append(batch, e); len(batch) >= w.opts.BatchSize {
				batch = w.flush(batch)
			}
		case <-tick.C:
			batch = w.flush(batch)
			w.reportDrops(false)
		case <-prune.C:
			w.prune()
		}
	}
}

// rowsPerInsert rows go into one multi-row INSERT: far fewer statement
// executions per batch than one INSERT per row.
const rowsPerInsert = 32

const insertHead = `INSERT INTO requests (ts, route, provider, model, key_name, stream, status, bytes,
	ttfb_us, duration_us, input_tokens, output_tokens, cache_tokens, cost_usd, error, fallback, guard, user_id) VALUES `

const rowPlaceholders = "(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"

func insertSQL(rows int) string {
	return insertHead + strings.TrimSuffix(strings.Repeat(rowPlaceholders+",", rows), ",")
}

// flush writes a batch in one transaction and returns the emptied slice.
func (w *Writer) flush(batch []event.Event) []event.Event {
	if len(batch) == 0 {
		return batch
	}
	if err := w.insert(batch); err != nil {
		w.opts.Log.Error("request log write failed", "rows", len(batch), "err", err)
		w.dropped.Add(int64(len(batch)))
		w.agg.reset()
	} else {
		w.written.Add(int64(len(batch)))
		w.agg.committed(time.Now(), rollupWindow)
	}
	return batch[:0]
}

func (w *Writer) insert(batch []event.Event) error {
	tx, err := w.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() // no-op after Commit
	clear(w.users)      // left over only if the previous batch failed
	full, err := tx.Prepare(insertSQL(rowsPerInsert))
	if err != nil {
		return err
	}
	defer full.Close()
	args := make([]any, 0, rowsPerInsert*18)
	for start := 0; start < len(batch); start += rowsPerInsert {
		chunk := batch[start:min(start+rowsPerInsert, len(batch))]
		args = args[:0]
		for _, e := range chunk {
			var x row
			args, x = w.appendRow(args, e)
			if err := w.agg.add(tx, x); err != nil {
				return err
			}
			w.users.add(e, x, w.opts.Location)
		}
		if len(chunk) == rowsPerInsert {
			_, err = full.Exec(args...)
		} else {
			_, err = tx.Exec(insertSQL(len(chunk)), args...)
		}
		if err != nil {
			return err
		}
	}
	if err := w.agg.write(tx); err != nil {
		return err
	}
	if err := w.users.write(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// appendRow adds the INSERT arguments of e and returns its rollup share;
// usage and cost are computed once for both.
func (w *Writer) appendRow(args []any, e event.Event) ([]any, row) {
	u := e.Usage()
	usd, priced := w.opts.Cost(e)
	var cost any // NULL when unpriced
	if priced {
		cost = usd
	} else {
		usd = 0 // never book an amount the cost function didn't vouch for
	}
	errText := ""
	if e.Err != nil {
		errText = e.Err.Error()
	}
	x := row{
		key:    rollupKey{minute: e.Time.Unix() / 60, provider: e.Provider, model: e.Model, key: e.Key},
		status: e.Status, input: u.Input, output: u.Output, cache: u.CacheRead + u.CacheWrite,
		cost: usd, priced: priced, duration: e.Duration, ttfb: e.TTFB,
	}
	return append(args, e.Time.UnixMilli(), e.Route, e.Provider, e.Model, e.Key, e.Stream, e.Status, e.Bytes,
		e.TTFB.Microseconds(), e.Duration.Microseconds(), u.Input, u.Output, x.cache, cost, errText, e.Fallback, e.Guard, e.User), x
}

// rollupWindow is how long minute aggregates stay in memory after their
// last write; later arrivals reload them from the database.
const rollupWindow = 5 * time.Minute

// dropReportEvery rate-limits the "entries dropped" warning.
const dropReportEvery = 30 * time.Second

// reportDrops warns when entries were dropped since the last report, so
// lost log rows are never silent.
func (w *Writer) reportDrops(final bool) {
	n := w.dropped.Load()
	if n == w.reported || (!final && time.Since(w.lastReport) < dropReportEvery) {
		return
	}
	w.opts.Log.Warn("request log dropped entries — the writer could not keep up",
		"dropped_since_last_report", n-w.reported, "dropped_total", n)
	w.reported, w.lastReport = n, time.Now()
}

// prune deletes rows past the retention windows in bounded chunks so a
// large backlog never holds the write lock for long.
func (w *Writer) prune() {
	if r := w.opts.StatsRetention; r > 0 {
		cutoff := time.Now().Add(-r).Unix() / 60
		if _, err := w.db.Exec(`DELETE FROM rollups WHERE minute < ?`, cutoff); err != nil {
			w.opts.Log.Error("stats prune failed", "err", err)
		}
		day := Day(time.Now().Add(-r), w.opts.Location)
		if _, err := w.db.Exec(`DELETE FROM user_daily WHERE day < ?`, day); err != nil {
			w.opts.Log.Error("user stats prune failed", "err", err)
		}
	}
	if w.opts.Retention <= 0 {
		return
	}
	cutoff := time.Now().Add(-w.opts.Retention).UnixMilli()
	for {
		res, err := w.db.Exec(`DELETE FROM requests WHERE id IN (SELECT id FROM requests WHERE ts < ? LIMIT 5000)`, cutoff)
		if err != nil {
			w.opts.Log.Error("request log prune failed", "err", err)
			return
		}
		if n, _ := res.RowsAffected(); n < 5000 {
			return
		}
	}
}
