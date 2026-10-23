// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// pendingTTL is how long a person has to consent.
const pendingTTL = 10 * time.Minute

// OwnerCLI starts an authorization from the command line; any signed-in
// web UI user may complete it (the CLI user opened the link themself).
const OwnerCLI = "cli"

// ErrOwner: a callback for an authorization another session started.
var ErrOwner = errors.New("this authorization was started in another session")

// Begin starts the authorization code flow for a connection and returns
// the URL to open in a browser. owner binds the request: only the same
// web UI session (or, for OwnerCLI, any signed-in one) may complete it.
func (m *Manager) Begin(ctx context.Context, name, owner, redirect string) (string, error) {
	if server, ok := strings.CutPrefix(name, "mcp:"); ok {
		if _, err := m.registered(ctx, server, redirect); err != nil { // discover and register on first use
			return "", err
		}
	}
	c, err := m.connection(ctx, name)
	if err != nil {
		return "", err
	}
	if c.Grant != config.GrantAuthorizationCode {
		return "", fmt.Errorf("OAuth connection %q uses %s: there is nothing to consent to", name, c.Grant)
	}
	state := random(32)
	p := store.OAuthPending{State: state, Connection: name, Owner: owner, Redirect: redirect,
		ExpiresAt: m.o.Now().Add(pendingTTL)}
	q := url.Values{"response_type": {"code"}, "client_id": {c.ClientID}, "redirect_uri": {redirect}, "state": {state}}
	if s := c.ScopeString(); s != "" {
		q.Set("scope", s)
	}
	if *c.PKCE {
		box, err := m.box()
		if err != nil {
			return "", err
		}
		verifier := random(32)
		p.Verifier = box.Seal([]byte(verifier), "oauth:pending:"+name)
		sum := sha256.Sum256([]byte(verifier))
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	for k, v := range c.Params {
		q.Set(k, v)
	}
	if c.Resource != "" {
		q.Set("resource", c.Resource)
	}
	if err := m.o.Store.AddPending(ctx, p); err != nil {
		return "", err
	}
	sep := "?"
	if strings.Contains(c.AuthorizeURL, "?") {
		sep = "&"
	}
	return c.AuthorizeURL + sep + q.Encode(), nil
}

// Callback is what the provider sent back to the redirect URL.
type Callback struct {
	State, Code       string
	Error, ErrorDescr string // the provider's error, e.g. access_denied
}

// Complete finishes an authorization: it checks the state (once, not
// expired, same owner), exchanges the code and stores the tokens. It
// returns the connection's name.
func (m *Manager) Complete(ctx context.Context, cb Callback, owner string) (string, error) {
	if cb.State == "" {
		return "", errors.New("the callback has no state")
	}
	p, err := m.o.Store.TakePending(ctx, cb.State)
	if err != nil {
		return "", err
	}
	if p.Owner != owner && !(p.Owner == OwnerCLI && strings.HasPrefix(owner, "ui:")) {
		return "", ErrOwner
	}
	if cb.Error != "" {
		msg := cb.Error
		if cb.ErrorDescr != "" {
			msg += ": " + cb.ErrorDescr
		}
		return p.Connection, fmt.Errorf("the provider refused: %s", msg)
	}
	if cb.Code == "" {
		return p.Connection, errors.New("the callback has no code")
	}
	c, err := m.connection(ctx, p.Connection)
	if err != nil {
		return p.Connection, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {cb.Code}, "redirect_uri": {p.Redirect}}
	if c.Resource != "" {
		form.Set("resource", c.Resource)
	}
	if len(p.Verifier) > 0 {
		box, err := m.box()
		if err != nil {
			return p.Connection, err
		}
		v, err := box.Open(p.Verifier, "oauth:pending:"+p.Connection)
		if err != nil {
			return p.Connection, err
		}
		form.Set("code_verifier", string(v))
	}
	l := m.lock(p.Connection)
	l.Lock()
	defer l.Unlock()
	tr, err := m.post(ctx, c, c.TokenURL, form)
	if err != nil {
		return p.Connection, err
	}
	if _, err := m.save(ctx, p.Connection, tr, nil); err != nil {
		return p.Connection, err
	}
	m.o.Log.Info("oauth connection connected", "connection", p.Connection)
	return p.Connection, nil
}

// random returns n random bytes, base64url without padding: states and
// PKCE verifiers (43 characters for 32 bytes, as RFC 7636 asks).
func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
