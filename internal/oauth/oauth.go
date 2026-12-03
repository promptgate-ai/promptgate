// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package oauth holds the tokens of the OAuth connections under
// oauth.connections: it runs the authorization code flow (with PKCE)
// and the client credentials grant, keeps the tokens sealed in the
// store, refreshes them before they expire and revokes them on
// disconnect. The API Gateway and the MCP gateway ask it for a token
// per request; callers never see one.
package oauth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Errors returned by Token.
var (
	// ErrNotConnected: nobody has consented yet (authorization code).
	ErrNotConnected = errors.New("not connected yet")
	// ErrNeedsReconnect: the provider refused the refresh token, or the
	// secret key changed; a person has to consent again.
	ErrNeedsReconnect = errors.New("needs to be connected again")
	// ErrUnknown: no such connection, or it is disabled.
	ErrUnknown = errors.New("no such OAuth connection")
)

// refreshEarly renews a token this long before it expires.
const refreshEarly = time.Minute

// Options wire the manager.
type Options struct {
	Config func() *config.Config // the live config
	Store  *store.OAuthStore
	// Box seals the tokens; LoadBox, when Box is nil, opens it on first
	// use — so no key file is made before a connection is used.
	Box     *secretbox.Box
	LoadBox func() (*secretbox.Box, error)
	Log     *slog.Logger
	Now     func() time.Time
	// Events hears of connections that need a person again; may be nil.
	Events *ops.Bus
}

// Manager hands out tokens. It is safe for concurrent use.
type Manager struct {
	o       Options
	mu      sync.Mutex
	locks   map[string]*sync.Mutex // per connection: one refresh at a time
	clients map[string]*http.Client
	stale   map[string]string // connection → access token a 401 rejected
	boxOnce sync.Once
	boxErr  error
	holder  string // this process, for leases other processes respect
}

// box returns the secret box, opening it on first use.
func (m *Manager) box() (*secretbox.Box, error) {
	m.boxOnce.Do(func() {
		if m.o.Box == nil && m.o.LoadBox != nil {
			m.o.Box, m.boxErr = m.o.LoadBox()
		}
		if m.o.Box == nil && m.boxErr == nil {
			m.boxErr = errors.New("oauth: no secret key")
		}
	})
	return m.o.Box, m.boxErr
}

// New returns a manager.
func New(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Manager{o: o, locks: map[string]*sync.Mutex{}, clients: map[string]*http.Client{}, stale: map[string]string{},
		holder: rand.Text()}
}

// Token is what goes upstream.
type Token struct {
	Access string
	Type   string // "Bearer" unless the provider says otherwise
}

// Header is the Authorization header value.
func (t Token) Header() string { return t.Type + " " + t.Access }

func (m *Manager) lock(name string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.locks[name]
	if !ok {
		l = &sync.Mutex{}
		m.locks[name] = l
	}
	return l
}

// Token returns a valid access token for a connection, refreshing it —
// or, for client credentials, fetching a new one — when it is about to
// expire or a 401 rejected it.
func (m *Manager) Token(ctx context.Context, name string) (Token, error) {
	c, err := m.connection(ctx, name)
	if err != nil {
		return Token{}, err
	}
	if t, ok, err := m.current(ctx, name); err != nil || ok {
		return t, err
	}
	l := m.lock(name)
	l.Lock()
	defer l.Unlock()
	// Someone else may have renewed it meanwhile — this process or the CLI.
	if t, ok, err := m.current(ctx, name); err != nil || ok {
		return t, err
	}
	if c.Grant == config.GrantClientCredentials {
		return m.clientCredentials(ctx, name, c)
	}
	return m.leased(ctx, name, false, func() (Token, error) {
		row, err := m.o.Store.Token(ctx, name)
		switch {
		case errors.Is(err, store.ErrNoToken) || (err == nil && len(row.Access) == 0):
			return Token{}, fmt.Errorf("OAuth connection %q is %w", name, ErrNotConnected)
		case err != nil:
			return Token{}, err
		}
		return m.refresh(ctx, name, c, row)
	})
}

// current returns the stored token when it is still good.
func (m *Manager) current(ctx context.Context, name string) (Token, bool, error) {
	row, err := m.o.Store.Token(ctx, name)
	if errors.Is(err, store.ErrNoToken) {
		return Token{}, false, nil
	}
	if err != nil {
		return Token{}, false, err
	}
	if len(row.Access) == 0 { // a registered client, no consent yet
		return Token{}, false, nil
	}
	if row.State == store.TokenNeedsReconnect {
		return Token{}, false, fmt.Errorf("OAuth connection %q %w: %s", name, ErrNeedsReconnect, row.Error)
	}
	box, err := m.box()
	if err != nil {
		return Token{}, false, err
	}
	access, err := box.Open(row.Access, sealContext(name, "access"))
	if err != nil {
		return Token{}, false, m.unreadable(ctx, name, err)
	}
	m.mu.Lock()
	rejected := m.stale[name] == string(access)
	m.mu.Unlock()
	if rejected || (!row.ExpiresAt.IsZero() && m.o.Now().Add(refreshEarly).After(row.ExpiresAt)) {
		return Token{}, false, nil
	}
	return Token{Access: string(access), Type: tokenType(row.TokenType)}, true, nil
}

// Invalidate marks a token an upstream rejected with 401: the next
// Token renews it. Tokens issued since are not affected.
func (m *Manager) Invalidate(name string, rejected Token) {
	m.mu.Lock()
	m.stale[name] = rejected.Access
	m.mu.Unlock()
}

// unreadable turns a token sealed with another key into a reconnect.
func (m *Manager) unreadable(ctx context.Context, name string, err error) error {
	msg := "the stored token can't be decrypted (" + err.Error() + ")"
	_ = m.o.Store.MarkToken(ctx, name, store.TokenNeedsReconnect, msg)
	m.needsReconnect(name, msg)
	return fmt.Errorf("OAuth connection %q %w: %s", name, ErrNeedsReconnect, msg)
}

// reconnect marks a connection that needs a person again.
func (m *Manager) reconnect(ctx context.Context, name, why string) (Token, error) {
	if err := m.o.Store.MarkToken(ctx, name, store.TokenNeedsReconnect, why); err != nil && !errors.Is(err, store.ErrNoToken) {
		return Token{}, err
	}
	m.o.Log.Warn("oauth connection needs to be connected again", "connection", name, "reason", why)
	m.needsReconnect(name, why)
	return Token{}, fmt.Errorf("OAuth connection %q %w: %s", name, ErrNeedsReconnect, why)
}

// needsReconnect publishes oauth.needs_reconnect.
func (m *Manager) needsReconnect(name, why string) {
	m.o.Events.Publish(ops.OAuthReconnect, map[string]any{"connection": name, "reason": ops.Scrub(why)})
}

func tokenType(t string) string {
	if t == "" || strings.EqualFold(t, "bearer") {
		return "Bearer"
	}
	return t
}

func sealContext(name, field string) string { return "oauth:" + name + ":" + field }

// Authorizer hands one connection's tokens to an upstream client.
type Authorizer struct {
	m    *Manager
	name string
}

// For returns the authorizer of a connection.
func (m *Manager) For(name string) Authorizer { return Authorizer{m: m, name: name} }

// Authorization returns the current Authorization header value.
func (a Authorizer) Authorization(ctx context.Context) (string, error) {
	t, err := a.m.Token(ctx, a.name)
	if errors.Is(err, ErrNotConnected) || errors.Is(err, ErrNeedsReconnect) {
		return "", fmt.Errorf("%w — connect it with: promptgate oauth connect %s", err, a.name)
	}
	if err != nil {
		return "", err
	}
	return t.Header(), nil
}

// Rejected marks a header value an upstream answered 401 to.
func (a Authorizer) Rejected(value string) {
	if _, access, ok := strings.Cut(value, " "); ok {
		a.m.Invalidate(a.name, Token{Access: access})
	}
}
