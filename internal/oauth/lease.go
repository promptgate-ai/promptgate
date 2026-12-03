// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// A refresh token may only be used once: providers that rotate them
// treat a second use as theft and revoke the connection. The gateway
// and a CLI command (oauth refresh, apis call, mcp call) share the
// tokens, so a renewal takes a lease in the store first, and a process
// that finds one waits for the other's token.
const (
	leaseFor  = 30 * time.Second
	waitOther = 20 * time.Second
	pollOther = 200 * time.Millisecond
)

// leased renews a connection's token under its lease. Unless force, a
// token the lease's last holder just stored is used instead.
func (m *Manager) leased(ctx context.Context, name string, force bool, renew func() (Token, error)) (Token, error) {
	deadline := time.Now().Add(waitOther)
	for {
		now := m.o.Now()
		got, err := m.o.Store.LeaseToken(ctx, name, m.holder, now.Add(leaseFor), now)
		if err != nil {
			return Token{}, err
		}
		if got {
			defer func() { _ = m.o.Store.ReleaseToken(context.WithoutCancel(ctx), name, m.holder) }()
			if !force {
				if t, ok, err := m.current(ctx, name); err != nil || ok {
					return t, err
				}
			}
			return renew()
		}
		if time.Now().After(deadline) {
			return Token{}, fmt.Errorf("OAuth connection %q: another process has been renewing the token for %s", name, waitOther)
		}
		select {
		case <-ctx.Done():
			return Token{}, ctx.Err()
		case <-time.After(pollOther):
		}
		if t, ok, err := m.current(ctx, name); err != nil || ok {
			return t, err // the other process's token
		}
	}
}

// refused handles a refresh token the provider rejected: when another
// process renewed meanwhile, its token is used; otherwise a person has
// to connect again.
func (m *Manager) refused(ctx context.Context, name string, used store.OAuthToken, err error) (Token, error) {
	if now, e := m.o.Store.Token(ctx, name); e == nil && !bytes.Equal(now.Refresh, used.Refresh) {
		if t, ok, e := m.current(ctx, name); e == nil && ok {
			return t, nil
		}
	}
	return m.reconnect(ctx, name, err.Error()+" — the refresh token was refused; providers that rotate refresh tokens "+
		"refuse one used twice and end the connection")
}

// saveRefreshed stores a renewed token. The provider may already have
// spent the old refresh token, so a failed write is tried again before
// it gives up.
func (m *Manager) saveRefreshed(ctx context.Context, name string, tr tokenResponse, previous []byte) (Token, error) {
	var err error
	for try := range 3 {
		var t Token
		if t, err = m.save(ctx, name, tr, previous); err == nil {
			return t, nil
		}
		time.Sleep(time.Duration(try+1) * 100 * time.Millisecond)
	}
	m.o.Log.Error("oauth: the renewed token could not be stored; the connection may need to be connected again",
		"connection", name, "err", err)
	return Token{}, fmt.Errorf("OAuth connection %q: storing the renewed token: %w", name, err)
}
