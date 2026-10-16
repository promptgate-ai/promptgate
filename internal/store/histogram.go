// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"encoding/binary"
	"errors"
	"math/bits"
	"sort"
	"time"
)

// Latency histograms use log-linear buckets (as in HDR histograms):
// values below 16 µs get their own bucket, above that every power of two
// is split into 16 sub-buckets. Reporting a bucket's midpoint bounds the
// error at ±1/32 (≈3 %), with at most ~500 buckets up to hours.
const (
	subBits  = 4
	subCount = 1 << subBits
)

func bucketOf(us int64) int64 {
	if us < subCount {
		return max(us, 0)
	}
	e := int64(bits.Len64(uint64(us))) - 1
	sub := (us >> (e - subBits)) & (subCount - 1)
	return (e-subBits+1)*subCount + sub
}

// bucketRange returns the inclusive value range of a bucket in µs.
func bucketRange(b int64) (lo, hi int64) {
	if b < subCount {
		return b, b
	}
	e := b/subCount + subBits - 1
	sub := b % subCount
	shift := e - subBits
	return (subCount + sub) << shift, ((subCount+sub+1)<<shift - 1)
}

// Hist counts values per bucket.
type Hist map[int64]int64

// Add records one value in µs.
func (h Hist) Add(us int64) { h[bucketOf(us)]++ }

// Merge adds other into h.
func (h Hist) Merge(other Hist) {
	for b, n := range other {
		h[b] += n
	}
}

// Quantile returns the nearest-rank percentile p (0–100) as a duration,
// using the bucket midpoint; zero for an empty histogram.
func (h Hist) Quantile(p int) time.Duration {
	var total int64
	keys := make([]int64, 0, len(h))
	for b, n := range h {
		keys = append(keys, b)
		total += n
	}
	if total == 0 {
		return 0
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	rank := (total*int64(p) + 99) / 100
	var seen int64
	for _, b := range keys {
		if seen += h[b]; seen >= max(rank, 1) {
			lo, hi := bucketRange(b)
			return time.Duration((lo+hi)/2) * time.Microsecond
		}
	}
	return 0 // unreachable
}

// Encode serialises h as sorted (bucket delta, count) uvarint pairs.
func (h Hist) Encode() []byte {
	keys := make([]int64, 0, len(h))
	for b := range h {
		keys = append(keys, b)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]byte, 0, len(keys)*3)
	var prev int64
	for _, b := range keys {
		out = binary.AppendUvarint(out, uint64(b-prev))
		out = binary.AppendUvarint(out, uint64(h[b]))
		prev = b
	}
	return out
}

var errHist = errors.New("store: corrupt histogram")

// DecodeHist reverses Encode.
func DecodeHist(data []byte) (Hist, error) {
	h := Hist{}
	var prev int64
	for len(data) > 0 {
		delta, n := binary.Uvarint(data)
		if n <= 0 {
			return nil, errHist
		}
		data = data[n:]
		count, m := binary.Uvarint(data)
		if m <= 0 {
			return nil, errHist
		}
		data = data[m:]
		prev += int64(delta)
		h[prev] += int64(count)
	}
	return h, nil
}
