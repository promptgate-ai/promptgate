// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package ratelimit enforces request rates with in-memory token buckets.
//
// Buckets live in the Limiter, not in the config snapshot, so a reload
// keeps every caller's state; the rule (rate and burst) is passed on each
// call and a changed rule simply applies from then on. The map is sharded
// to keep lock contention negligible at tens of thousands of requests per
// second.
package ratelimit

import (
	"hash/maphash"
	"math"
	"sync"
	"time"
)

// Scope separates bucket namespaces, so a key and a provider of the same
// name never share a bucket.
type Scope uint8

// Scopes.
const (
	ScopeKey Scope = iota
	ScopeModel
	ScopeProvider
	// ScopeUser buckets are named by UserName, per key and end user.
	ScopeUser
	// ScopeEndpoint buckets are named by the AI Gateway endpoint.
	ScopeEndpoint
	// ScopeMCPServer and ScopeMCPTool buckets are named by the MCP
	// server and by server/tool.
	ScopeMCPServer
	ScopeMCPTool
	// ScopeAPI buckets are named by the API Gateway API.
	ScopeAPI
)

// UserName names the bucket of user under key: the same id sent with
// two keys is two users.
func UserName(key, user string) string { return key + "\x00" + user }

// Rule is one limit: Rate tokens per second, at most Burst saved up.
type Rule struct {
	Rate  float64
	Burst float64
}

// Key names one bucket.
type Key struct {
	Scope Scope
	Name  string
}

const (
	shardCount = 64
	// pruneAt is the shard size from which idle buckets are dropped when
	// a new one is added. Configured names keep shards far below it; end
	// users can pass it.
	pruneAt = 4096
)

type bucket struct {
	tokens float64
	last   int64 // unix nanos of the last refill
	rule   Rule
}

type shard struct {
	mu sync.Mutex
	m  map[Key]*bucket
	// nextPrune is the size that triggers the next prune: twice what a
	// prune left, so many active buckets don't make every insert scan
	// the shard.
	nextPrune int
	scanned   int      // buckets prunes looked at, for the amortisation test
	_         [24]byte // keep shards on separate cache lines
}

// Limiter holds the buckets. The zero value is not usable; call New.
type Limiter struct {
	seed   maphash.Seed
	shards [shardCount]shard
	denied func(Key)
}

// OnDeny sets a hook called after each refusal, outside the bucket's
// lock; it must not block. Call it before the limiter is used.
func (l *Limiter) OnDeny(fn func(Key)) { l.denied = fn }

// New returns an empty Limiter.
func New() *Limiter {
	l := &Limiter{seed: maphash.MakeSeed()}
	for i := range l.shards {
		l.shards[i].m = make(map[Key]*bucket)
	}
	return l
}

func (l *Limiter) shard(k Key) *shard {
	return &l.shards[maphash.String(l.seed, k.Name)%shardCount]
}

// Take spends one token from k's bucket. When none is left it returns
// false and how long until one will be.
func (l *Limiter) Take(k Key, r Rule, now time.Time) (bool, time.Duration) {
	ok, wait := l.take(k, r, now)
	if !ok && l.denied != nil {
		l.denied(k)
	}
	return ok, wait
}

func (l *Limiter) take(k Key, r Rule, now time.Time) (bool, time.Duration) {
	ns := now.UnixNano()
	s := l.shard(k)
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.m[k]
	if b == nil {
		if len(s.m) >= max(pruneAt, s.nextPrune) {
			s.prune(ns)
			s.nextPrune = 2 * len(s.m)
		}
		b = &bucket{tokens: r.Burst, last: ns}
		s.m[k] = b
	}
	b.refill(r, ns)
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / r.Rate * float64(time.Second))
	return false, wait
}

// Refund returns a token taken by a request that was then refused by a
// later limit, so one rejection doesn't cost the caller twice.
func (l *Limiter) Refund(k Key) {
	s := l.shard(k)
	s.mu.Lock()
	if b := s.m[k]; b != nil {
		b.tokens = math.Min(b.rule.Burst, b.tokens+1)
	}
	s.mu.Unlock()
}

// Len reports the number of buckets (for tests and diagnostics).
func (l *Limiter) Len() int {
	n := 0
	for i := range l.shards {
		s := &l.shards[i]
		s.mu.Lock()
		n += len(s.m)
		s.mu.Unlock()
	}
	return n
}

func (b *bucket) refill(r Rule, ns int64) {
	if elapsed := ns - b.last; elapsed > 0 {
		b.tokens += float64(elapsed) / float64(time.Second) * r.Rate
		b.last = ns
	}
	b.tokens = math.Min(b.tokens, r.Burst) // also applies a lowered burst after reload
	b.rule = r
}

// prune drops buckets that have refilled completely: forgetting them is
// indistinguishable from keeping them.
func (s *shard) prune(ns int64) {
	s.scanned += len(s.m)
	for k, b := range s.m {
		full := b.tokens + float64(ns-b.last)/float64(time.Second)*b.rule.Rate
		if full >= b.rule.Burst {
			delete(s.m, k)
		}
	}
}
