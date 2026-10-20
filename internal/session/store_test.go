// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package session

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

func msg(role, text string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"role": role, "content": text})
	return b
}

func TestStoreScopeAndExpiry(t *testing.T) {
	s := New(10)
	now := time.Now()
	sc := Scope{Endpoint: "e", Key: "k", User: "u", Format: "openai"}
	id := NewID()
	if !ValidID(id) || ValidID("s_short") || ValidID(id[:23]+"!") {
		t.Fatalf("ids: %s", id)
	}
	s.Append(id, sc, Limits{TTL: time.Minute}, now, msg("user", "hi"), msg("assistant", "hello"))
	if h, ok := s.History(id, sc, now); !ok || len(h) != 2 {
		t.Fatalf("history %v %v", h, ok)
	}
	for _, other := range []Scope{{"e", "k2", "u", "openai"}, {"e", "k", "u2", "openai"}, {"e2", "k", "u", "openai"}, {"e", "k", "u", "anthropic"}} {
		if _, ok := s.History(id, other, now); ok {
			t.Errorf("scope %+v sees the session", other)
		}
	}
	s.Append(id, Scope{Endpoint: "x"}, Limits{TTL: time.Hour}, now, msg("user", "hijack"))
	if h, _ := s.History(id, sc, now); len(h) != 2 {
		t.Error("another scope must not append")
	}
	if _, ok := s.History(id, sc, now.Add(2*time.Minute)); ok || s.Len() != 0 {
		t.Error("expired sessions are gone")
	}
	s.Append("a", sc, Limits{TTL: time.Second}, now, msg("user", "x"))
	s.Sweep(now.Add(time.Hour))
	if s.Len() != 0 {
		t.Error("sweep")
	}
	s.Append("old", sc, Limits{TTL: time.Second}, now, msg("user", "x"))
	s.Append("new", sc, Limits{TTL: time.Hour}, now.Add(2*time.Minute), msg("user", "y"))
	if s.Len() != 1 {
		t.Error("Append sweeps expired sessions once a minute")
	}
}

func TestStoreBoundedLRU(t *testing.T) {
	s := New(3)
	now := time.Now()
	sc := Scope{Endpoint: "e"}
	for i := range 4 {
		s.Append(strconv.Itoa(i), sc, Limits{TTL: time.Hour}, now, msg("user", "x"))
		if i == 2 {
			s.History("0", sc, now) // touch: "1" is now the oldest
		}
	}
	if _, ok := s.History("1", sc, now); ok || s.Len() != 3 {
		t.Errorf("least recently used must go first (len %d)", s.Len())
	}
	if _, ok := s.History("0", sc, now); !ok {
		t.Error("touched session must stay")
	}
}

func TestFitKeepsWholeTurns(t *testing.T) {
	h := []json.RawMessage{msg("user", "1"), msg("assistant", "a"), msg("user", "2"), msg("assistant", "b"), msg("user", "3")}
	if got := Fit(h, 3, 0); len(got) != 3 || string(got[0]) != string(h[2]) {
		t.Errorf("max 3 messages keeps whole turns from a user message: %s", got)
	}
	if got := Fit(h, 2, 0); len(got) != 1 || string(got[0]) != string(h[4]) {
		t.Errorf("max 2 drops the assistant message left without its question: %s", got)
	}
	if got := Fit(h, 0, 0); len(got) != 5 {
		t.Error("no bounds, no trim")
	}
	if got := Fit(h, 0, Tokens(h[2:])); len(got) != 3 {
		t.Errorf("token bound: %d", len(got))
	}
}
