// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/ops"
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
	// Events hears of dropped entries; may be nil.
	Events *ops.Bus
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
	mcpAgg     *rollups // MCP gateway minutes
	apiAgg     *rollups // API Gateway minutes
	users      userDays // per batch
	days       *days    // per batch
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
	w := &Writer{db: db, opts: opts, queue: make(chan event.Event, opts.QueueSize), done: make(chan struct{}), agg: newRollups("rollups"), mcpAgg: newRollups("mcp_rollups"), apiAgg: newRollups("api_rollups"), users: userDays{}, days: newDays()}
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

// flush writes a batch in one transaction and returns the emptied slice.
func (w *Writer) flush(batch []event.Event) []event.Event {
	if len(batch) == 0 {
		return batch
	}
	if err := w.insert(batch); err != nil {
		w.opts.Log.Error("request log write failed", "rows", len(batch), "err", err)
		w.dropped.Add(int64(len(batch)))
		w.agg.reset()
		w.mcpAgg.reset()
		w.apiAgg.reset()
	} else {
		w.written.Add(int64(len(batch)))
		w.agg.committed(time.Now(), rollupWindow)
		w.mcpAgg.committed(time.Now(), rollupWindow)
		w.apiAgg.committed(time.Now(), rollupWindow)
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
	clear(w.days.m)
	full, err := tx.Prepare(insertSQL(rowsPerInsert))
	if err != nil {
		return err
	}
	defer full.Close()
	args := make([]any, 0, rowsPerInsert*columns)
	for start := 0; start < len(batch); start += rowsPerInsert {
		chunk := batch[start:min(start+rowsPerInsert, len(batch))]
		args = args[:0]
		for _, e := range chunk {
			var x row
			args, x = w.appendRow(args, e)
			if own := w.surfaceAgg(e.Surface); own != nil {
				if err := own.add(tx, x); err != nil {
					return err
				}
				continue
			}
			if err := w.agg.add(tx, x); err != nil {
				return err
			}
			w.users.add(e, x, w.opts.Location)
			w.days.add(e, x, w.opts.Location)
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
	if err := w.mcpAgg.write(tx); err != nil {
		return err
	}
	if err := w.apiAgg.write(tx); err != nil {
		return err
	}
	if err := w.users.write(tx); err != nil {
		return err
	}
	if err := w.days.write(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// surfaceAgg is the own rollups of MCP and API Gateway requests, so
// model stats, cost, budgets and anomalies never see them; nil for
// model requests.
func (w *Writer) surfaceAgg(s event.Surface) *rollups {
	switch s {
	case event.SurfaceMCP:
		return w.mcpAgg
	case event.SurfaceAPI:
		return w.apiAgg
	}
	return nil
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
	w.opts.Events.Publish(ops.LogDropped, map[string]any{"dropped": n - w.reported, "dropped_total": n})
	w.reported, w.lastReport = n, time.Now()
}

// prune deletes rows past the retention windows in bounded chunks so a
// large backlog never holds the write lock for long.
func (w *Writer) prune() {
	if r := w.opts.StatsRetention; r > 0 {
		cutoff := time.Now().Add(-r).Unix() / 60
		for _, table := range []string{"rollups", "mcp_rollups", "api_rollups"} {
			if _, err := w.db.Exec(`DELETE FROM `+table+` WHERE minute < ?`, cutoff); err != nil {
				w.opts.Log.Error("stats prune failed", "table", table, "err", err)
			}
		}
		day := Day(time.Now().Add(-r), w.opts.Location)
		if _, err := w.db.Exec(`DELETE FROM user_daily WHERE day < ?`, day); err != nil {
			w.opts.Log.Error("user stats prune failed", "err", err)
		}
		if _, err := w.db.Exec(`DELETE FROM daily WHERE day < ?`, day); err != nil {
			w.opts.Log.Error("daily stats prune failed", "err", err)
		}
		if _, err := w.db.Exec(`DELETE FROM anomalies WHERE bucket < ?`, time.Now().Add(-r).Unix()); err != nil {
			w.opts.Log.Error("anomaly prune failed", "err", err)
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
