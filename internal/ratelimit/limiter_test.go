// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ratelimit

import (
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
