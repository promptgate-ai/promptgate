// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package ops carries operational events — a budget running out, a
// provider failing, an MCP server going down — from where they are
// noticed to whoever listens: webhooks, metrics, the audit trail.
//
// Publishing never blocks. Every subscriber has a bounded queue; when it
// is full the event is dropped for that subscriber and counted, so a
// slow webhook receiver can never slow down a request.
package ops

import (
	"crypto/rand"
	"encoding/base32"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Event is one operational event. Its JSON form is the payload webhooks
// deliver.
type Event struct {
	Type string         `json:"type"`
	ID   string         `json:"id"`
	Time time.Time      `json:"timestamp"`
	Data map[string]any `json:"data"`
}

// Bus fans events out to subscribers. A nil *Bus is valid and drops
// everything, so publishers need no checks.
type Bus struct {
	now func() time.Time

	mu     sync.RWMutex
	subs   []*Subscription
	closed bool

	pmu       sync.Mutex
	published map[string]uint64

	gate gate
}

// New returns an empty bus.
func New() *Bus {
	return &Bus{now: time.Now, published: map[string]uint64{}, gate: gate{m: map[string]*mark{}}}
}

// Subscription receives the events its filter accepts.
type Subscription struct {
	name    string
	ch      chan Event
	match   func(typ string) bool
	dropped atomic.Uint64
}

// Events is the subscription's queue; it is closed by Bus.Close.
func (s *Subscription) Events() <-chan Event { return s.ch }

// Dropped counts the events lost because the queue was full.
func (s *Subscription) Dropped() uint64 { return s.dropped.Load() }

// Subscribe adds a subscriber named name (for metrics) with a queue of
// size events; match selects event types, nil for all.
func (b *Bus) Subscribe(name string, size int, match func(typ string) bool) *Subscription {
	s := &Subscription{name: name, ch: make(chan Event, max(size, 1)), match: match}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(s.ch)
		return s
	}
	b.subs = append(b.subs, s)
	return s
}

// Unsubscribe removes s and closes its queue.
func (b *Bus) Unsubscribe(s *Subscription) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, x := range b.subs {
		if x == s {
			b.subs = append(b.subs[:i:i], b.subs[i+1:]...)
			close(s.ch)
			return
		}
	}
}

// Publish sends an event of type typ to every matching subscriber.
func (b *Bus) Publish(typ string, data map[string]any) {
	if b == nil {
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	e := Event{Type: typ, ID: NewID(), Time: b.now().UTC(), Data: data}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for _, s := range b.subs {
		if s.match != nil && !s.match(typ) {
			continue
		}
		select {
		case s.ch <- e:
		default:
			s.dropped.Add(1)
		}
	}
	b.count(typ)
}

func (b *Bus) count(typ string) {
	b.pmu.Lock()
	b.published[typ]++
	b.pmu.Unlock()
}

// Close closes every subscription's queue; later events are dropped.
func (b *Bus) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for _, s := range b.subs {
		close(s.ch)
	}
	b.subs = nil
}

// Stats reports events published per type and dropped per subscriber.
func (b *Bus) Stats() (published, dropped map[string]uint64) {
	published, dropped = map[string]uint64{}, map[string]uint64{}
	if b == nil {
		return published, dropped
	}
	b.pmu.Lock()
	for k, v := range b.published {
		published[k] = v
	}
	b.pmu.Unlock()
	b.mu.RLock()
	for _, s := range b.subs {
		dropped[s.name] += s.Dropped()
	}
	b.mu.RUnlock()
	return published, dropped
}

// Subscribers lists the subscriber names, sorted.
func (b *Bus) Subscribers() []string {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, 0, len(b.subs))
	for _, s := range b.subs {
		out = append(out, s.name)
	}
	sort.Strings(out)
	return out
}

var idEncoding = base32.NewEncoding("0123456789abcdefghjkmnpqrstvwxyz").WithPadding(base32.NoPadding)

// NewID returns a unique event id: "evt_" and 26 characters that sort
// by creation time to the millisecond.
func NewID() string {
	var b [16]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	_, _ = rand.Read(b[6:])
	return "evt_" + idEncoding.EncodeToString(b[:])
}
