// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOAuthTokens(t *testing.T) {
	s, err := OpenOAuth(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if _, err := s.Token(ctx, "github"); !errors.Is(err, ErrNoToken) {
		t.Errorf("empty: %v", err)
	}
	exp := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	tok := OAuthToken{Connection: "github", Access: []byte{1, 2}, Refresh: []byte{3}, TokenType: "bearer", Scope: "repo",
		ExpiresAt: exp, ObtainedAt: time.Now()}
	if err := s.SaveToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	got, err := s.Token(ctx, "github")
	if err != nil || !bytes.Equal(got.Access, []byte{1, 2}) || got.State != TokenConnected || !got.ExpiresAt.Equal(exp) || got.Client != nil {
		t.Fatalf("token = %+v %v", got, err)
	}
	if err := s.MarkToken(ctx, "github", TokenNeedsReconnect, "invalid_grant"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkToken(ctx, "ghost", TokenNeedsReconnect, ""); !errors.Is(err, ErrNoToken) {
		t.Errorf("mark unknown: %v", err)
	}
	tok.Connection, tok.ExpiresAt = "jira", time.Time{}
	_ = s.SaveToken(ctx, tok)
	all, err := s.Tokens(ctx)
	if err != nil || len(all) != 2 || all[0].Connection != "github" || all[0].State != TokenNeedsReconnect || all[0].Error != "invalid_grant" ||
		!all[1].ExpiresAt.IsZero() {
		t.Errorf("tokens = %+v %v", all, err)
	}
	if err := s.DeleteToken(ctx, "github"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Token(ctx, "github"); !errors.Is(err, ErrNoToken) {
		t.Errorf("deleted: %v", err)
	}
}

func TestOAuthPending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.db")
	s, err := OpenOAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	p := OAuthPending{State: "st4te", Connection: "github", Verifier: []byte{9}, Owner: "ui:s1", Redirect: "https://x/cb",
		ExpiresAt: time.Now().Add(10 * time.Minute)}
	if err := s.AddPending(ctx, p); err != nil {
		t.Fatal(err)
	}
	_ = s.AddPending(ctx, OAuthPending{State: "old", Connection: "x", Owner: "o", Redirect: "r", ExpiresAt: time.Now().Add(-time.Second)})
	// The table holds only the hash of a state.
	var raw string
	_ = s.db.QueryRow(`SELECT group_concat(state_hash) FROM oauth_pending`).Scan(&raw)
	if strings.Contains(raw, "st4te") {
		t.Error("plain state stored")
	}
	got, err := s.TakePending(ctx, "st4te")
	if err != nil || got.Connection != "github" || got.Owner != "ui:s1" || got.Redirect != "https://x/cb" || got.Verifier[0] != 9 {
		t.Fatalf("take = %+v %v", got, err)
	}
	for _, state := range []string{"st4te", "old", "never"} { // used once, expired, unknown
		if _, err := s.TakePending(ctx, state); !errors.Is(err, ErrNoPending) {
			t.Errorf("%s: %v", state, err)
		}
	}
}

func TestOAuthLease(t *testing.T) {
	st, err := OpenOAuth(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, now := t.Context(), time.Now()
	soon := now.Add(30 * time.Second)
	for _, c := range []struct {
		holder string
		at     time.Time
		want   bool
	}{
		{"gateway", now, true},
		{"cli", now, false},                  // the gateway holds it
		{"gateway", now, true},               // its own again
		{"cli", soon.Add(time.Second), true}, // run out
		{"gateway", soon.Add(time.Second), false},
	} {
		got, err := st.LeaseToken(ctx, "github", c.holder, c.at.Add(30*time.Second), c.at)
		if err != nil || got != c.want {
			t.Errorf("%s at %v: %v %v", c.holder, c.at.Sub(now), got, err)
		}
	}
	if err := st.ReleaseToken(ctx, "github", "gateway"); err != nil { // not its lease: nothing happens
		t.Fatal(err)
	}
	if got, _ := st.LeaseToken(ctx, "github", "gateway", soon.Add(2*time.Second), soon.Add(time.Second)); got {
		t.Error("released another's lease")
	}
	_ = st.ReleaseToken(ctx, "github", "cli")
	if got, _ := st.LeaseToken(ctx, "github", "gateway", soon, now); !got {
		t.Error("a released lease is free")
	}
}
