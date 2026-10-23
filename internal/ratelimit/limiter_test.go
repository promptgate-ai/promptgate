// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ratelimit

import (
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var t0 = time.Unix(1_700_000_000, 0)

func TestBurstThenRefill(t *testing.T) {
	l := New()
	k, r := Key{ScopeKey, "ci"}, Rule{Rate: 1, Burst: 3} // 60/m, burst 3
	for i := range 3 {
		if ok, _ := l.Take(k, r, t0); !ok {
			t.Fatalf("take %d refused within burst", i)
		}
	}
	ok, wait := l.Take(k, r, t0)
	if ok || wait != time.Second {
		t.Fatalf("over burst: ok=%v wait=%v", ok, wait)
	}
	if ok, wait := l.Take(k, r, t0.Add(500*time.Millisecond)); ok || wait != 500*time.Millisecond {
		t.Fatalf("half refilled: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.Take(k, r, t0.Add(time.Second)); !ok {
		t.Fatal("refilled token refused")
	}
	if ok, _ := l.Take(k, r, t0.Add(time.Hour)); !ok {
		t.Fatal("idle bucket refused")
	}
}

func TestScopesAreSeparate(t *testing.T) {
	l := New()
	r := Rule{Rate: 1, Burst: 1}
	l.Take(Key{ScopeKey, "x"}, r, t0)
	if ok, _ := l.Take(Key{ScopeProvider, "x"}, r, t0); !ok {
		t.Error("provider x shares the bucket of key x")
	}
}

func TestRefund(t *testing.T) {
	l := New()
	k, r := Key{ScopeModel, "fast"}, Rule{Rate: 1, Burst: 1}
	l.Take(k, r, t0)
	l.Refund(k)
	l.Refund(k) // never above burst
	l.Refund(Key{ScopeModel, "unknown"})
	if ok, _ := l.Take(k, r, t0); !ok {
		t.Fatal("refunded token missing")
	}
	if ok, _ := l.Take(k, r, t0); ok {
		t.Fatal("refund exceeded burst")
	}
}

func TestLoweredBurstApplies(t *testing.T) {
	l := New()
	k := Key{ScopeKey, "k"}
	l.Take(k, Rule{Rate: 1, Burst: 100}, t0)
	small := Rule{Rate: 1, Burst: 1}
	l.Take(k, small, t0)
	if ok, _ := l.Take(k, small, t0); ok {
		t.Error("old, larger burst still in effect after a rule change")
	}
}

func TestPruneDropsIdleBuckets(t *testing.T) {
	l := New()
	r := Rule{Rate: 1000, Burst: 1}
	for i := range shardCount * pruneAt * 2 {
		l.Take(Key{ScopeKey, strconv.Itoa(i)}, r, t0.Add(time.Duration(i)*time.Millisecond))
	}
	if n := l.Len(); n > shardCount*pruneAt {
		t.Errorf("buckets grew to %d despite pruning", n)
	}
}

func TestConcurrentTakesNeverExceedBurst(t *testing.T) {
	l := New()
	k, r := Key{ScopeProvider, "openai"}, Rule{Rate: 0.001, Burst: 100}
	var granted atomic.Int64
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 50 {
				if ok, _ := l.Take(k, r, t0); ok {
					granted.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if granted.Load() != 100 {
		t.Errorf("granted %d, want exactly the burst of 100", granted.Load())
	}
}

func BenchmarkTake(b *testing.B) {
	l := New()
	r := Rule{Rate: 1e9, Burst: 1e9}
	keys := []Key{{ScopeKey, "team"}, {ScopeModel, "fast"}, {ScopeProvider, "openai"}}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i, now := 0, time.Now()
		for pb.Next() {
			l.Take(keys[i%3], r, now)
			i++
		}
	})
}

func TestUserBucketsPerKey(t *testing.T) {
	l := New()
	r := Rule{Rate: 0.001, Burst: 1}
	a, b := Key{ScopeUser, UserName("shop", "42")}, Key{ScopeUser, UserName("app", "42")}
	if ok, _ := l.Take(a, r, t0); !ok {
		t.Fatal("first take")
	}
	if ok, _ := l.Take(b, r, t0); !ok {
		t.Error("the same id under another key is another user")
	}
	if ok, _ := l.Take(a, r, t0); ok {
		t.Error("user 42 of shop is used up")
	}
	// "a\x00b" can't be confused with key "a" + user "b" spelled differently:
	// user ids never contain a NUL byte.
	if UserName("a", "b") == UserName("a\x00", "b") || UserName("", "x") == UserName("x", "") {
		t.Error("names must be unambiguous")
	}
}

// Many active users: a prune that frees nothing must not repeat on every
// new bucket, or each insert scans the whole shard.
func TestPruneIsAmortised(t *testing.T) {
	l := New()
	r := Rule{Rate: 0.001, Burst: 2} // nothing refills: every bucket stays active
	n := shardCount * pruneAt * 3
	for i := range n {
		l.Take(Key{ScopeUser, UserName("k", strconv.Itoa(i))}, r, t0)
	}
	if l.Len() != n {
		t.Fatalf("active buckets must survive pruning: %d of %d", l.Len(), n)
	}
	// Each prune lets a shard double before the next, so all prunes
	// together look at fewer buckets than were inserted, twice over; a
	// prune on every insert past the threshold would look at billions.
	scanned := 0
	for i := range l.shards {
		scanned += l.shards[i].scanned
	}
	if scanned > 2*n {
		t.Errorf("prunes looked at %d buckets for %d inserts: pruning is not amortised", scanned, n)
	}
}

// BenchmarkTakeManyUsers: one check per request over 100,000 users, and
// the memory their buckets hold.
func BenchmarkTakeManyUsers(b *testing.B) {
	const users = 100000
	names := make([]Key, users)
	for i := range names {
		names[i] = Key{ScopeUser, UserName("shop", "customer-"+strconv.Itoa(i))}
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	l := New()
	r := Rule{Rate: 0.5, Burst: 30}
	for _, k := range names {
		l.Take(k, r, t0)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	perUser := float64(after.HeapAlloc-before.HeapAlloc) / users
	b.ResetTimer() // also drops reported metrics: report afterwards
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i, now := 0, t0
		for pb.Next() {
			l.Take(names[i%users], r, now)
			i += 7919
		}
	})
	b.ReportMetric(perUser, "B/user")
}

func TestOnDeny(t *testing.T) {
	l := New()
	var denied []Key
	l.OnDeny(func(k Key) {
		l.Refund(k) // the hook runs outside the bucket's lock
		denied = append(denied, k)
	})
	k := Key{Scope: ScopeKey, Name: "ci"}
	r := Rule{Rate: 0.001, Burst: 1}
	now := time.Now()
	if ok, _ := l.Take(k, r, now); !ok {
		t.Fatal("first take refused")
	}
	if len(denied) != 0 {
		t.Fatal("hook called on a grant")
	}
	if ok, _ := l.Take(Key{Scope: ScopeKey, Name: "other"}, Rule{Rate: 0.001, Burst: 0}, now); ok {
		t.Fatal("empty bucket granted")
	}
	if len(denied) != 1 || denied[0].Name != "other" {
		t.Fatalf("denied = %v", denied)
	}
}
