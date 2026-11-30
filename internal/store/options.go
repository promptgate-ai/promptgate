// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"log/slog"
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
	// Sealer encrypts request and response bodies; nil stores them as
	// sent (tests, and logs opened without a key).
	Sealer Sealer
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
