// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package session keeps the conversation history of AI Gateway endpoint
// sessions in memory: bounded in number, expiring after their TTL, and
// scoped to the endpoint, key and end user that started them.
package session

import (
	"container/list"
	"crypto/rand"
	"encoding/json"
	"sync"
	"time"
)

// Scope is who may continue a session: the same endpoint, key and user.
type Scope struct {
	Endpoint, Key, User string
	Format              string // wire format of the stored messages
}

// Limits bound one session's history.
type Limits struct {
	TTL         time.Duration
	MaxMessages int // 0: unlimited
	MaxTokens   int // estimated as characters / 4; 0: unlimited
	Trim        bool
}

type entry struct {
	id      string
	scope   Scope
	msgs    []json.RawMessage
	expires time.Time
	el      *list.Element
}

// Store holds sessions. It is safe for concurrent use.
type Store struct {
	mu  sync.Mutex
	m   map[string]*entry
	lru *list.List // front = most recently used
	max int
	// nextSweep is when Append next drops expired sessions, so memory is
	// freed without a background goroutine.
	nextSweep time.Time
}

// New returns a store keeping at most max sessions; the least recently
// used is dropped beyond that.
func New(max int) *Store {
	return &Store{m: map[string]*entry{}, lru: list.New(), max: max}
}

// NewID returns a fresh session id: "s_" and 22 base62 characters
// (128 random bits).
func NewID() string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	var b [22]byte
	rand.Read(b[:]) // never fails (crypto/rand)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "s_" + string(b[:])
}

// ValidID reports whether id has the shape NewID produces.
func ValidID(id string) bool {
	if len(id) != 24 || id[:2] != "s_" {
		return false
	}
	for i := 2; i < len(id); i++ {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// History returns a copy of a session's messages. ok is false for an
// unknown or expired session, or one started in another scope — the
// caller can't tell which, so ids can't be probed.
func (s *Store) History(id string, sc Scope, now time.Time) ([]json.RawMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.m[id]
	if !ok || e.scope != sc {
		return nil, false
	}
	if now.After(e.expires) {
		s.drop(e)
		return nil, false
	}
	s.lru.MoveToFront(e.el)
	return append([]json.RawMessage(nil), e.msgs...), true
}

// Append adds a turn and renews the TTL, creating the session if
// needed. Over the limits the oldest messages are dropped (Trim) — the
// caller checked the reject case before the provider was called.
func (s *Store) Append(id string, sc Scope, l Limits, now time.Time, msgs ...json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.After(s.nextSweep) {
		s.sweep(now)
		s.nextSweep = now.Add(time.Minute)
	}
	e, ok := s.m[id]
	if ok && e.scope != sc {
		return
	}
	if !ok {
		e = &entry{id: id, scope: sc}
		e.el = s.lru.PushFront(e)
		s.m[id] = e
		for s.max > 0 && len(s.m) > s.max {
			s.drop(s.lru.Back().Value.(*entry))
		}
	} else {
		s.lru.MoveToFront(e.el)
	}
	e.msgs = Fit(append(e.msgs, msgs...), l.MaxMessages, l.MaxTokens)
	e.expires = now.Add(l.TTL)
}

// Len is the number of live and not yet swept sessions.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

// Sweep drops expired sessions; Append does it once a minute.
func (s *Store) Sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
}

func (s *Store) sweep(now time.Time) {
	for _, e := range s.m {
		if now.After(e.expires) {
			s.drop(e)
		}
	}
}

func (s *Store) drop(e *entry) {
	s.lru.Remove(e.el)
	delete(s.m, e.id)
}

// Tokens estimates messages as characters / 4.
func Tokens(msgs []json.RawMessage) int {
	n := 0
	for _, m := range msgs {
		n += len(m)
	}
	return n / 4
}

// Fit drops the oldest messages until at most maxMsgs remain and they
// fit maxTokens (0: no bound). It keeps whole turns where it can: the
// history starts with a user message.
func Fit(msgs []json.RawMessage, maxMsgs, maxTokens int) []json.RawMessage {
	for len(msgs) > 0 && (maxMsgs > 0 && len(msgs) > maxMsgs || maxTokens > 0 && Tokens(msgs) > maxTokens) {
		msgs = msgs[1:]
		for len(msgs) > 0 && !isUser(msgs[0]) {
			msgs = msgs[1:]
		}
	}
	return msgs
}

func isUser(m json.RawMessage) bool {
	var r struct {
		Role string `json:"role"`
	}
	return json.Unmarshal(m, &r) == nil && r.Role == "user"
}
