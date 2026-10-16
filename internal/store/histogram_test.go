// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func TestBucketsAreMonotonicAndCover(t *testing.T) {
	prev := int64(-1)
	for us := int64(0); us < 1<<22; us += 1 + us/50 {
		b := bucketOf(us)
		if b < prev {
			t.Fatalf("bucket(%d)=%d below previous %d", us, b, prev)
		}
		lo, hi := bucketRange(b)
		if us < lo || us > hi {
			t.Fatalf("value %d outside its bucket [%d,%d]", us, lo, hi)
		}
		prev = b
	}
	if bucketOf(-5) != 0 {
		t.Error("negative values clamp to bucket 0")
	}
	if b := bucketOf(int64(10 * time.Hour / time.Microsecond)); b > 600 {
		t.Errorf("10h needs bucket %d — too many buckets", b)
	}
}

func TestQuantileAccuracy(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	h := Hist{}
	var exact []int64
	for i := 0; i < 20000; i++ {
		v := int64(r.ExpFloat64() * 2000) // ~2 ms mean, long tail
		h.Add(v)
		exact = append(exact, v)
	}
	slices.Sort(exact)
	for _, p := range []int{50, 90, 95, 99} {
		want := float64(exact[(len(exact)*p+99)/100-1])
		got := float64(h.Quantile(p) / time.Microsecond)
		if want > 50 && math.Abs(got-want)/want > 0.035 {
			t.Errorf("p%d = %.0fµs, exact %.0fµs (error %.1f%%)", p, got, want, 100*math.Abs(got-want)/want)
		}
	}
	if (Hist{}).Quantile(50) != 0 {
		t.Error("empty histogram has no quantile")
	}
	one := Hist{}
	one.Add(7)
	if one.Quantile(99) != 7*time.Microsecond {
		t.Errorf("exact small values: %v", one.Quantile(99))
	}
}

func TestEncodeDecodeMerge(t *testing.T) {
	h := Hist{}
	for _, v := range []int64{3, 3, 900, 1_500_000, 42} {
		h.Add(v)
	}
	back, err := DecodeHist(h.Encode())
	if err != nil || len(back) != len(h) {
		t.Fatalf("round trip: %v %v", back, err)
	}
	for b, n := range h {
		if back[b] != n {
			t.Errorf("bucket %d: %d != %d", b, back[b], n)
		}
	}
	back.Merge(h)
	if back[bucketOf(3)] != 4 {
		t.Errorf("merge: %v", back)
	}
	if empty, err := DecodeHist(nil); err != nil || len(empty) != 0 {
		t.Error("empty blob is an empty histogram")
	}
	for _, bad := range [][]byte{{0x80}, {0x01}, {0x01, 0x80}} {
		if _, err := DecodeHist(bad); err == nil {
			t.Errorf("corrupt %v must fail", bad)
		}
	}
}
