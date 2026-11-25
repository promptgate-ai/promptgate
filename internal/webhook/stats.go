// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package webhook

import (
	"context"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// Stats counts one webhook's deliveries since the gateway started;
// Pending is the queue as last seen.
type Stats struct {
	Delivered, Retried, GivenUp, Dropped uint64
	Pending                              int
}

// Stats reports every webhook's counters.
func (d *Dispatcher) Stats() map[string]Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]Stats, len(d.stats))
	for k, v := range d.stats {
		out[k] = *v
	}
	return out
}

// stat returns name's counters; the caller holds d.mu.
func (d *Dispatcher) stat(name string) *Stats {
	s := d.stats[name]
	if s == nil {
		s = &Stats{}
		d.stats[name] = s
	}
	return s
}

// count records the outcome of an attempt.
func (d *Dispatcher) count(name string, next store.Delivery) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.stat(name)
	switch next.State {
	case store.DeliveryDelivered:
		s.Delivered++
	case store.DeliveryFailed:
		s.GivenUp++
	default:
		s.Retried++
	}
}

// notePending records the queue lengths for Stats.
func (d *Dispatcher) notePending(ctx context.Context) {
	pending, err := d.o.Store.PendingCounts(ctx)
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for name := range d.o.Config().Webhooks {
		d.stat(name).Pending = pending[name]
	}
}
