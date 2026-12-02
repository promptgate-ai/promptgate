// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// Legacy sessions live in memory. A session the gateway forgot — after
// a restart, idle expiry or eviction — answers 404, and the agent opens
// a new one, as the transport prescribes.
const (
	maxSessions = 10000
	sessionIdle = 24 * time.Hour
)

// session is one legacy initialize session, bound to the key that
// opened it.
type session struct {
	id      string
	key     string
	version string
	client  mcp.Implementation
	used    time.Time // guarded by sessions.mu
	// elicit: the client can be asked (form elicitation, 2025-06-18 on).
	elicit bool

	mu       sync.Mutex
	inflight map[string]context.CancelFunc
	asks     map[string]chan *mcp.Message // PromptGate's own requests to the client, by id
}

// await registers one of PromptGate's requests to the client; its
// answer arrives through deliver.
func (s *session) await(key string) chan *mcp.Message {
	ch := make(chan *mcp.Message, 1)
	s.mu.Lock()
	s.asks[key] = ch
	s.mu.Unlock()
	return ch
}

func (s *session) forget(key string) {
	s.mu.Lock()
	delete(s.asks, key)
	s.mu.Unlock()
}

// deliver hands the client's response to the request waiting for it;
// responses to nothing are dropped.
func (s *session) deliver(m *mcp.Message) {
	k, ok := mcp.IDKey(m.ID)
	if !ok {
		return
	}
	s.mu.Lock()
	ch := s.asks[k]
	delete(s.asks, k)
	s.mu.Unlock()
	if ch != nil {
		ch <- m
	}
}

func (s *session) track(id string, cancel context.CancelFunc) {
	s.mu.Lock()
	s.inflight[id] = cancel
	s.mu.Unlock()
}

func (s *session) untrack(id string) {
	s.mu.Lock()
	delete(s.inflight, id)
	s.mu.Unlock()
}

func (s *session) cancel(id string) {
	s.mu.Lock()
	cancel := s.inflight[id]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *session) cancelAll() {
	s.mu.Lock()
	for _, cancel := range s.inflight {
		cancel()
	}
	s.mu.Unlock()
}

type sessions struct {
	mu  sync.Mutex
	m   map[string]*session
	now func() time.Time
}

func newSessions() *sessions {
	return &sessions{m: map[string]*session{}, now: time.Now}
}

// create opens a session; at the limit the longest unused one goes.
func (ss *sessions) create(key, version string, client mcp.Implementation) *session {
	var b [16]byte
	_, _ = rand.Read(b[:])
	s := &session{id: hex.EncodeToString(b[:]), key: key, version: version, client: client,
		inflight: map[string]context.CancelFunc{}, asks: map[string]chan *mcp.Message{}}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	now := ss.now()
	s.used = now
	if len(ss.m) >= maxSessions {
		var oldest *session
		for _, o := range ss.m {
			if now.Sub(o.used) > sessionIdle {
				ss.drop(o)
			} else if oldest == nil || o.used.Before(oldest.used) {
				oldest = o
			}
		}
		if len(ss.m) >= maxSessions && oldest != nil {
			ss.drop(oldest)
		}
	}
	ss.m[s.id] = s
	return s
}

// get returns a live session of key and marks it used.
func (ss *sessions) get(id, key string) *session {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s := ss.m[id]
	if s == nil || s.key != key {
		return nil
	}
	now := ss.now()
	if now.Sub(s.used) > sessionIdle {
		ss.drop(s)
		return nil
	}
	s.used = now
	return s
}

// remove ends a session of key; false when there is none.
func (ss *sessions) remove(id, key string) bool {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s := ss.m[id]
	if s == nil || s.key != key {
		return false
	}
	ss.drop(s)
	return true
}

func (ss *sessions) clear() {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for _, s := range ss.m {
		ss.drop(s)
	}
}

func (ss *sessions) len() int {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return len(ss.m)
}

// drop removes s and cancels what it still runs; ss.mu is held.
func (ss *sessions) drop(s *session) {
	delete(ss.m, s.id)
	s.cancelAll()
}
