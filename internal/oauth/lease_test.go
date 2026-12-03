// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth/oauthtest"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Two processes — the gateway and a CLI command — renew one connection
// at the same time, against a provider that rotates refresh tokens and
// revokes everything when one is used twice: one renewal, both get it.
func TestRefreshAcrossProcesses(t *testing.T) {
	e := newEnv(t, func(as *oauthtest.Server, _ *config.OAuthConnection) {
		as.Rotate, as.RevokeOnReuse, as.TTL = true, true, time.Hour
	})
	if _, err := e.connect(t, "cli", "cli"); err != nil {
		t.Fatal(err)
	}
	other := New(Options{Config: func() *config.Config { return e.cfg }, Store: e.st, Box: e.box, Now: e.clock})
	e.advance(2 * time.Hour)
	var wg sync.WaitGroup
	tokens := make([]Token, 8)
	errs := make([]error, 8)
	for i := range tokens {
		m := e.m
		if i%2 == 1 {
			m = other
		}
		wg.Go(func() { tokens[i], errs[i] = m.Token(context.Background(), "app") })
	}
	wg.Wait()
	for i := range tokens {
		if errs[i] != nil || !e.as.Valid(tokens[i].Access) {
			t.Errorf("%d: %+v %v", i, tokens[i], errs[i])
		}
	}
	if n := e.as.Count("refresh_token"); n != 1 {
		t.Errorf("%d renewals, want 1", n)
	}
	if row, _ := e.st.Token(context.Background(), "app"); row.State != store.TokenConnected {
		t.Errorf("state %s: %s", row.State, row.Error)
	}
	// A forced renewal (oauth refresh) renews even a good token, once.
	if err := other.Refresh(context.Background(), "app"); err != nil || e.as.Count("refresh_token") != 2 {
		t.Errorf("refresh: %v, %d renewals", err, e.as.Count("refresh_token"))
	}
}

// A process whose refresh token another one already used, at a provider
// that only rotates: it takes the token the other stored.
func TestRefusedAfterOthersRenewal(t *testing.T) {
	e := newEnv(t, func(as *oauthtest.Server, _ *config.OAuthConnection) { as.Rotate, as.TTL = true, time.Hour })
	if _, err := e.connect(t, "cli", "cli"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	stale, _ := e.st.Token(ctx, "app")
	if err := e.m.Refresh(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	c, _ := e.m.connection(ctx, "app")
	tok, err := e.m.refresh(ctx, "app", c, stale)
	if err != nil || !e.as.Valid(tok.Access) {
		t.Errorf("stale refresh: %+v %v", tok, err)
	}
	if row, _ := e.st.Token(ctx, "app"); row.State != store.TokenConnected {
		t.Errorf("state %s", row.State)
	}
}

// Another process holding the lease: wait for its token.
func TestWaitsForLeaseHolder(t *testing.T) {
	e := newEnv(t, func(as *oauthtest.Server, _ *config.OAuthConnection) { as.Rotate, as.TTL = true, time.Hour })
	if _, err := e.connect(t, "cli", "cli"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e.advance(2 * time.Hour)
	if ok, _ := e.st.LeaseToken(ctx, "app", "someone else", e.clock().Add(leaseFor), e.clock()); !ok {
		t.Fatal("lease")
	}
	other := New(Options{Config: func() *config.Config { return e.cfg }, Store: e.st, Box: e.box, Now: e.clock})
	go func() {
		time.Sleep(3 * pollOther)
		other.holder = "someone else" // the holder renews
		_ = other.Refresh(ctx, "app")
	}()
	tok, err := e.m.Token(ctx, "app")
	if err != nil || !e.as.Valid(tok.Access) || e.as.Count("refresh_token") != 1 {
		t.Errorf("waited: %+v %v, %d renewals", tok, err, e.as.Count("refresh_token"))
	}
}
