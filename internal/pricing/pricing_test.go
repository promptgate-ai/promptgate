// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pricing

import (
	"math"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestBuiltinLookup(t *testing.T) {
	tab, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if tab.Len() < 300 || tab.Generated == "" {
		t.Fatalf("embedded table too small: %d models", tab.Len())
	}
	p, ok := tab.Lookup("openai", "gpt-4o-mini")
	if !ok || p.Input != 0.15 || p.Output != 0.6 {
		t.Fatalf("gpt-4o-mini = %+v %v", p, ok)
	}
	if dated, ok := tab.Lookup("openai", "gpt-4o-mini-2099-01-01"); !ok || dated != p {
		t.Errorf("dated snapshot must fall back by prefix: %+v %v", dated, ok)
	}
	for _, c := range [][2]string{{"openai", ""}, {"nope", "gpt-4o"}, {"openai", "zzz-unknown"}} {
		if _, ok := tab.Lookup(c[0], c[1]); ok {
			t.Errorf("Lookup(%q,%q) should miss", c[0], c[1])
		}
	}
}

func TestLongestPrefixWins(t *testing.T) {
	tab, err := New(map[string]config.Price{
		"acme/model":      {Input: 1, Output: 1},
		"acme/model-mini": {Input: 2, Output: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := tab.Lookup("acme", "model-mini-2026"); p.Input != 2 {
		t.Errorf("longest prefix must win, got %+v", p)
	}
	if p, _ := tab.Lookup("acme", "model-x"); p.Input != 1 {
		t.Errorf("shorter prefix fallback, got %+v", p)
	}
}

func TestOverridesWin(t *testing.T) {
	tab, err := New(map[string]config.Price{"openai/gpt-4o-mini": {Input: 9, Output: 9}})
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := tab.Lookup("openai", "gpt-4o-mini"); p.Input != 9 {
		t.Errorf("override ignored: %+v", p)
	}
	if _, err := New(map[string]config.Price{"no-slash": {}}); err == nil {
		t.Error("malformed override key must fail")
	}
}

func TestCost(t *testing.T) {
	u := usage.Usage{Input: 1_000_000, Output: 500_000, CacheRead: 2_000_000, CacheWrite: 100_000}
	full := Price{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}
	if got, want := full.Cost(u), 3+7.5+0.6+0.375; math.Abs(got-want) > 1e-9 {
		t.Errorf("cost = %v, want %v", got, want)
	}
	noCache := Price{Input: 1, Output: 2}
	if got, want := noCache.Cost(u), 1+1+2+0.1; math.Abs(got-want) > 1e-9 {
		t.Errorf("cache billed as input: got %v, want %v", got, want)
	}
}

func BenchmarkLookupPrefix(b *testing.B) {
	tab, _ := New(nil)
	b.ReportAllocs()
	for b.Loop() {
		tab.Lookup("openai", "gpt-4o-mini-2099-01-01")
	}
}

func TestEach(t *testing.T) {
	tab, err := New(map[string]config.Price{"zz/custom": {Input: 1, Output: 2}})
	if err != nil {
		t.Fatal(err)
	}
	n, last, seen := 0, "", false
	tab.Each(func(prov, model string, p Price) {
		key := prov + "/" + model
		if key < last {
			t.Fatalf("not sorted: %s after %s", key, last)
		}
		last = key
		n++
		seen = seen || (key == "zz/custom" && p.Output == 2)
	})
	if n != tab.Len() || !seen {
		t.Errorf("%d of %d, override seen %v", n, tab.Len(), seen)
	}
}
