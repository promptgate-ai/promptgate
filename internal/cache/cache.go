// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package cache keeps AI Gateway answers in memory: bounded by total
// size, least recently used out first, each entry with its own expiry.
package cache

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// Entry is one cached answer, as the provider sent it.
type Entry struct {
	Status          int
	ContentType     string
	Body            []byte
	Provider, Model string
	expires         time.Time
	key             string
	el              *list.Element
}

func (e *Entry) size() int64 { return int64(len(e.Body)+len(e.key)+len(e.ContentType)) + 128 }

// Cache is safe for concurrent use.
type Cache struct {
	mu       sync.Mutex
	m        map[string]*Entry
	lru      *list.List
	bytes    int64
	maxBytes int64
}

// New returns a cache holding at most maxBytes.
func New(maxBytes int64) *Cache {
	return &Cache{m: map[string]*Entry{}, lru: list.New(), maxBytes: maxBytes}
}

// Key hashes the parts that make two requests the same.
func Key(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		var n [8]byte
		for i, l := 0, len(p); i < 8; i, l = i+1, l>>8 {
			n[i] = byte(l)
		}
		h.Write(n[:]) // length prefix: parts can't run into each other
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Get returns a live entry. The returned entry must not be modified.
func (c *Cache) Get(key string, now time.Time) (*Entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok {
		return nil, false
	}
	if now.After(e.expires) {
		c.drop(e)
		return nil, false
	}
	c.lru.MoveToFront(e.el)
	return e, true
}

// Put stores e under key for ttl. An entry bigger than a quarter of the
// cache is not stored.
func (c *Cache) Put(key string, e Entry, ttl time.Duration, now time.Time) {
	e.key, e.expires = key, now.Add(ttl)
	if e.size() > c.maxBytes/4 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.m[key]; ok {
		c.drop(old)
	}
	stored := &e
	stored.el = c.lru.PushFront(stored)
	c.m[key] = stored
	c.bytes += stored.size()
	for c.bytes > c.maxBytes {
		c.drop(c.lru.Back().Value.(*Entry))
	}
}

// Stats reports entries and bytes held.
func (c *Cache) Stats() (entries int, bytes int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m), c.bytes
}

func (c *Cache) drop(e *Entry) {
	c.lru.Remove(e.el)
	delete(c.m, e.key)
	c.bytes -= e.size()
}
