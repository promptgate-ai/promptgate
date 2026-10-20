// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"sync"
	"time"
)

// Failed sign-ins allowed per window before further attempts are
// refused (v1 parity: 5 per user, 20 per address).
const (
	failsPerUser = 5
	failsPerIP   = 20
	failWindow   = 15 * time.Minute
	maxTracked   = 10000
)

// throttle counts failed sign-ins per user name and per address.
type throttle struct {
	mu   sync.Mutex
	hits map[string]*window
	now  func() time.Time
}

type window struct {
	n     int
	reset time.Time
}

func newThrottle(now func() time.Time) *throttle {
	return &throttle{hits: map[string]*window{}, now: now}
}

// blocked reports whether key has used up its attempts, and for how long.
func (t *throttle) blocked(key string, limit int) (bool, time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	w, ok := t.hits[key]
	now := t.now()
	if !ok || now.After(w.reset) {
		return false, 0
	}
	return w.n >= limit, w.reset.Sub(now)
}

// fail counts one failed attempt for key.
func (t *throttle) fail(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if len(t.hits) >= maxTracked {
		t.sweep(now)
	}
	w, ok := t.hits[key]
	if !ok || now.After(w.reset) {
		w = &window{reset: now.Add(failWindow)}
		t.hits[key] = w
	}
	w.n++
}

// clear forgets key, e.g. after a successful sign-in.
func (t *throttle) clear(key string) {
	t.mu.Lock()
	delete(t.hits, key)
	t.mu.Unlock()
}

// sweep drops expired windows, then those older than half a window,
// and as a last resort all of them: the map stays bounded under a flood
// of addresses (which needs thousands of them to reset a counter).
func (t *throttle) sweep(now time.Time) {
	for k, w := range t.hits {
		if now.After(w.reset) {
			delete(t.hits, k)
		}
	}
	if len(t.hits) < maxTracked {
		return
	}
	cut := now.Add(failWindow / 2)
	for k, w := range t.hits {
		if w.reset.Before(cut) {
			delete(t.hits, k)
		}
	}
	if len(t.hits) >= maxTracked {
		clear(t.hits)
	}
}
