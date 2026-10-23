// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package budget counts what each key, end user and provider spends per
// calendar day and month, and tells the proxy when a budget is used up.
//
// Spend is known only once a response has finished, so requests are
// checked against what was spent before they started: a request that
// begins under budget completes, even if it ends above it. Charging runs
// on the tracker's own goroutine, off the request path.
package budget

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/ops"
)

// Scope separates the counters of keys, providers and the total.
type Scope uint8

// Scopes.
const (
	ScopeTotal Scope = iota
	ScopeKey
	ScopeProvider
	// ScopeUser counters are named by UserName.
	ScopeUser
	// ScopeEndpoint counters are named by the AI Gateway endpoint.
	ScopeEndpoint
)

// UserName names the counter of an end user under a pg_ key ("" for
// passthrough). user is the id as logged — hashed with users.log:
// hashed — because that is what events and the request log carry.
func UserName(key, user string) string { return key + "\x00" + user }

func (s Scope) String() string {
	switch s {
	case ScopeKey:
		return "key"
	case ScopeUser:
		return "user"
	case ScopeProvider:
		return "provider"
	case ScopeEndpoint:
		return "endpoint"
	}
	return "total"
}

// Spend is usage within the current day and month.
type Spend struct {
	DayUSD, MonthUSD       float64
	DayTokens, MonthTokens int64
}

type counterKey struct {
	scope Scope
	name  string
}

type counter struct {
	mu         sync.Mutex
	day, month int64 // start of the periods the sums belong to
	s          Spend
}

type item struct {
	e   event.Event
	ack chan struct{} // set for Flush markers
}

// Tracker holds the counters. It outlives config snapshots.
type Tracker struct {
	loc   *time.Location
	cost  func(event.Event) (float64, bool)
	win   atomic.Pointer[window]
	swept atomic.Int64 // month start of the last sweepUsers
	mu    sync.RWMutex
	m     map[counterKey]*counter
	queue chan item
	done  chan struct{}
	once  sync.Once
	// events, when set, hears of budgets that reach WarnAt or run out.
	events *ops.Bus
}

// New starts a tracker. Days and months begin at midnight in loc; cost
// prices an event (the same function the request log uses).
func New(loc *time.Location, cost func(event.Event) (float64, bool)) *Tracker {
	t := &Tracker{loc: loc, cost: cost, m: map[counterKey]*counter{},
		queue: make(chan item, 8192), done: make(chan struct{})}
	go t.loop()
	return t
}

// Observe queues a finished request for charging. It never drops: when
// the queue is full the request is charged inline, because a lost charge
// would let spend slip past a budget.
func (t *Tracker) Observe(e event.Event) {
	if e.Tap == nil {
		return // refused before reaching a provider: nothing was spent
	}
	select {
	case t.queue <- item{e: e}:
	default:
		t.charge(e)
	}
}

// Flush waits until everything queued so far is charged.
func (t *Tracker) Flush() {
	ack := make(chan struct{})
	t.queue <- item{ack: ack}
	<-ack
}

// Close charges what is queued and stops the tracker.
func (t *Tracker) Close() {
	t.once.Do(func() { close(t.queue) })
	<-t.done
}

func (t *Tracker) loop() {
	defer close(t.done)
	for it := range t.queue {
		if it.ack != nil {
			close(it.ack)
			continue
		}
		t.charge(it.e)
	}
}

func (t *Tracker) charge(e event.Event) {
	u := e.Usage()
	usd, priced := t.cost(e)
	if !priced {
		usd = 0
	}
	if u.Total() == 0 && usd == 0 {
		return
	}
	w := t.window(e.Time)
	add := Spend{DayUSD: usd, MonthUSD: usd, DayTokens: u.Total(), MonthTokens: u.Total()}
	t.add(counterKey{ScopeTotal, ""}, w, add)
	t.add(counterKey{ScopeProvider, e.Provider}, w, add)
	if e.Key != "" {
		t.add(counterKey{ScopeKey, e.Key}, w, add)
	}
	if ep := e.Extras().Endpoint; ep != "" {
		t.add(counterKey{ScopeEndpoint, ep}, w, add)
	}
	if e.User != "" {
		t.sweepUsers(w)
		t.add(counterKey{ScopeUser, UserName(e.Key, e.User)}, w, add)
	}
}

// sweepUsers drops user counters of past months once per month: they
// count for nothing, and there may be a great many of them.
func (t *Tracker) sweepUsers(w *window) {
	if t.swept.Load() >= w.monthStart {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, c := range t.m {
		if k.scope != ScopeUser {
			continue
		}
		c.mu.Lock()
		old := c.month != 0 && c.month < w.monthStart // 0: just created, about to be charged
		c.mu.Unlock()
		if old {
			delete(t.m, k)
		}
	}
	t.swept.Store(w.monthStart)
}

// Seed adds spend recorded before this process started.
func (t *Tracker) Seed(scope Scope, name string, s Spend, now time.Time) {
	t.add(counterKey{scope, name}, t.window(now), s)
}

// add books s into the periods of w; sums of an older period are
// replaced, and spend for a period that has already ended is ignored.
func (t *Tracker) add(k counterKey, w *window, s Spend) {
	c := t.counter(k)
	c.mu.Lock()
	defer c.mu.Unlock()
	if w.monthStart > c.month {
		c.month, c.s.MonthUSD, c.s.MonthTokens = w.monthStart, 0, 0
	}
	if w.dayStart > c.day {
		c.day, c.s.DayUSD, c.s.DayTokens = w.dayStart, 0, 0
	}
	if w.monthStart == c.month {
		c.s.MonthUSD += s.MonthUSD
		c.s.MonthTokens += s.MonthTokens
	}
	if w.dayStart == c.day {
		c.s.DayUSD += s.DayUSD
		c.s.DayTokens += s.DayTokens
	}
}

func (t *Tracker) counter(k counterKey) *counter {
	t.mu.RLock()
	c := t.m[k]
	t.mu.RUnlock()
	if c != nil {
		return c
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if c = t.m[k]; c == nil {
		c = &counter{}
		t.m[k] = c
	}
	return c
}

// Spent returns the spend of name in the periods containing now.
func (t *Tracker) Spent(scope Scope, name string, now time.Time) Spend {
	t.mu.RLock()
	c := t.m[counterKey{scope, name}]
	t.mu.RUnlock()
	if c == nil {
		return Spend{}
	}
	w := t.window(now)
	c.mu.Lock()
	defer c.mu.Unlock()
	var s Spend
	if c.month == w.monthStart {
		s.MonthUSD, s.MonthTokens = c.s.MonthUSD, c.s.MonthTokens
	}
	if c.day == w.dayStart {
		s.DayUSD, s.DayTokens = c.s.DayUSD, c.s.DayTokens
	}
	return s
}

// Each calls fn with the spend of every counter in the periods
// containing now; counters with nothing spent in them are skipped.
func (t *Tracker) Each(now time.Time, fn func(scope Scope, name string, s Spend)) {
	t.mu.RLock()
	keys := make([]counterKey, 0, len(t.m))
	for k := range t.m {
		keys = append(keys, k)
	}
	t.mu.RUnlock()
	for _, k := range keys {
		if s := t.Spent(k.scope, k.name, now); s != (Spend{}) {
			fn(k.scope, k.name, s)
		}
	}
}
