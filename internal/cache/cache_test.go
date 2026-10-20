// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cache

import (
	"bytes"
	"testing"
	"time"
)

func TestCacheExpiryAndBound(t *testing.T) {
	c := New(4096)
	now := time.Now()
	c.Put("a", Entry{Status: 200, Body: []byte("one")}, time.Minute, now)
	if e, ok := c.Get("a", now); !ok || string(e.Body) != "one" {
		t.Fatal("get")
	}
	if _, ok := c.Get("a", now.Add(2*time.Minute)); ok {
		t.Error("expired entry served")
	}
	if n, b := c.Stats(); n != 0 || b != 0 {
		t.Errorf("expired entry kept: %d %d", n, b)
	}
	c.Put("big", Entry{Body: bytes.Repeat([]byte("x"), 2000)}, time.Hour, now)
	if _, ok := c.Get("big", now); ok {
		t.Error("an entry over a quarter of the cache is not stored")
	}
	for _, k := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		c.Put(k, Entry{Body: bytes.Repeat([]byte("x"), 500)}, time.Hour, now)
		c.Get("1", now) // keep "1" recent
	}
	if _, ok := c.Get("1", now); !ok {
		t.Error("recently used entry evicted")
	}
	if _, ok := c.Get("2", now); ok {
		t.Error("least recently used entry kept")
	}
	if _, b := c.Stats(); b > 4096 {
		t.Errorf("over the bound: %d", b)
	}
}

func TestKeyParts(t *testing.T) {
	if Key([]byte("ab"), []byte("c")) == Key([]byte("a"), []byte("bc")) {
		t.Error("parts must not run into each other")
	}
	if Key([]byte("a")) != Key([]byte("a")) || len(Key()) != 64 {
		t.Error("key must be a stable SHA-256")
	}
}
