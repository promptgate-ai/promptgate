// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"sync"
	"time"
)

// sweepAt is the number of marks from which expired ones are dropped
// when a new one is added.
const sweepAt = 4096

// gate remembers which keys have fired recently, so a stuck client or a
// budget that stays exhausted for days produces one event, not one per
// request.
type gate struct {
	mu        sync.Mutex
	m         map[string]*mark
	nextSweep int
}

type mark struct {
	until      time.Time
	suppressed int // events held back since the last one sent
}

// pass reports whether key may fire at now, and how many events for it
// were held back since it last did. Firing closes the key until until.
func (g *gate) pass(key string, now, until time.Time, count bool) (bool, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	m := g.m[key]
	if m != nil && now.Before(m.until) {
		if count {
			m.suppressed++
		}
		return false, 0
	}
	held := 0
	if m == nil {
		if len(g.m) >= max(sweepAt, g.nextSweep) {
			g.sweep(now)
			g.nextSweep = 2 * len(g.m)
		}
		m = &mark{}
		g.m[key] = m
	} else {
		held = m.suppressed
	}
	m.until, m.suppressed = until, 0
	return true, held
}

func (g *gate) sweep(now time.Time) {
	for k, m := range g.m {
		// A held-back count is kept a while for the key's next event.
		if !now.Before(m.until) && (m.suppressed == 0 || now.Sub(m.until) > time.Hour) {
			delete(g.m, k)
		}
	}
}

// Once publishes the event unless key already fired before until; a
// budget exceeded fires once per period, keyed with the period's end.
func (b *Bus) Once(key string, until time.Time, typ string, data map[string]any) bool {
	if b == nil {
		return false
	}
	if ok, _ := b.gate.pass(key, b.now(), until, false); !ok {
		return false
	}
	b.Publish(typ, data)
	return true
}

// Throttle publishes the first event per key and window. The next one
// sent carries in data["repeated"] how many were held back meanwhile.
func (b *Bus) Throttle(key string, window time.Duration, typ string, data map[string]any) bool {
	if b == nil {
		return false
	}
	now := b.now()
	ok, held := b.gate.pass(key, now, now.Add(window), true)
	if !ok {
		return false
	}
	if data == nil {
		data = map[string]any{}
	}
	if held > 0 {
		data["repeated"] = held
	}
	b.Publish(typ, data)
	return true
}
