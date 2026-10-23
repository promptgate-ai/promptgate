// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/netguard"
	"github.com/promptgate-ai/promptgate/internal/oauth/presets"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// tokenResponse is a token endpoint's answer (RFC 6749 §5).
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    any    `json:"expires_in"` // a number, or a string at some providers
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

// providerError is an error answer of a token endpoint.
type providerError struct {
	Status            int
	Code, Description string
}

func (e *providerError) Error() string {
	msg := fmt.Sprintf("token endpoint answered %d", e.Status)
	if e.Code != "" {
		msg += " " + e.Code
	}
	if e.Description != "" {
		msg += ": " + e.Description
	}
	return msg
}

// invalidGrant reports a refresh token the provider no longer accepts.
func invalidGrant(err error) bool {
	var pe *providerError
	return errors.As(err, &pe) && (pe.Code == "invalid_grant" || pe.Code == "unauthorized_client" ||
		pe.Code == "invalid_client" || pe.Status == http.StatusUnauthorized)
}

// post sends a form to a token endpoint with the connection's client
// authentication and reads the token it answers with.
func (m *Manager) post(ctx context.Context, c config.OAuthConnection, endpoint string, form url.Values) (tokenResponse, error) {
	if c.TokenAuth == presets.AuthBasic {
		// RFC 6749 §2.3.1: the credentials are form-encoded first.
		form.Del("client_secret")
	} else {
		form.Set("client_id", c.ClientID)
		if c.ClientSecret != "" {
			form.Set("client_secret", c.ClientSecret)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json") // GitHub answers form-encoded without it
	if c.TokenAuth == presets.AuthBasic {
		req.SetBasicAuth(url.QueryEscape(c.ClientID), url.QueryEscape(c.ClientSecret))
	}
	resp, err := m.client().Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("token endpoint: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("token endpoint: %w", err)
	}
	var tr tokenResponse
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt == "application/x-www-form-urlencoded" || mt == "text/plain" {
		v, _ := url.ParseQuery(string(body))
		tr = tokenResponse{AccessToken: v.Get("access_token"), TokenType: v.Get("token_type"), ExpiresIn: v.Get("expires_in"),
			RefreshToken: v.Get("refresh_token"), Scope: v.Get("scope"), Error: v.Get("error"), Description: v.Get("error_description")}
	} else if err := json.Unmarshal(body, &tr); err != nil && resp.StatusCode < 300 {
		return tokenResponse{}, fmt.Errorf("token endpoint answered %d with no token", resp.StatusCode)
	}
	if resp.StatusCode >= 300 || tr.Error != "" || tr.AccessToken == "" {
		return tokenResponse{}, &providerError{Status: resp.StatusCode, Code: tr.Error, Description: tr.Description}
	}
	return tr, nil
}

// save seals and stores a token answer. A refresh answer without a
// refresh token keeps the previous one (most providers don't rotate).
func (m *Manager) save(ctx context.Context, name string, tr tokenResponse, previousRefresh []byte) (Token, error) {
	box, err := m.box()
	if err != nil {
		return Token{}, err
	}
	now := m.o.Now()
	row := store.OAuthToken{Connection: name, TokenType: tr.TokenType, Scope: tr.Scope, ObtainedAt: now,
		Access: box.Seal([]byte(tr.AccessToken), sealContext(name, "access")), Refresh: previousRefresh}
	if prev, err := m.o.Store.Token(ctx, name); err == nil {
		row.Client = prev.Client // a registered client stays with its tokens
	}
	if tr.RefreshToken != "" {
		row.Refresh = box.Seal([]byte(tr.RefreshToken), sealContext(name, "refresh"))
	}
	if secs := seconds(tr.ExpiresIn); secs > 0 {
		row.ExpiresAt = now.Add(time.Duration(secs) * time.Second)
	}
	if err := m.o.Store.SaveToken(ctx, row); err != nil {
		return Token{}, err
	}
	return Token{Access: tr.AccessToken, Type: tokenType(tr.TokenType)}, nil
}

func seconds(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case string:
		var s int64
		_, _ = fmt.Sscan(n, &s)
		return s
	}
	return 0
}

// refresh renews an authorization code token with its refresh token.
func (m *Manager) refresh(ctx context.Context, name string, c config.OAuthConnection, row store.OAuthToken) (Token, error) {
	if len(row.Refresh) == 0 {
		return m.reconnect(ctx, name, "the token expired and the provider gave no refresh token")
	}
	box, err := m.box()
	if err != nil {
		return Token{}, err
	}
	rt, err := box.Open(row.Refresh, sealContext(name, "refresh"))
	if err != nil {
		return Token{}, m.unreadable(ctx, name, err)
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {string(rt)}}
	if c.Resource != "" {
		form.Set("resource", c.Resource)
	}
	tr, err := m.post(ctx, c, c.RefreshURL, form)
	if invalidGrant(err) {
		return m.reconnect(ctx, name, err.Error())
	}
	if err != nil {
		return Token{}, fmt.Errorf("OAuth connection %q: refresh: %w", name, err)
	}
	m.o.Log.Info("oauth token refreshed", "connection", name)
	return m.save(ctx, name, tr, row.Refresh)
}

// reconnect marks a connection that needs a person again.
func (m *Manager) reconnect(ctx context.Context, name, why string) (Token, error) {
	if err := m.o.Store.MarkToken(ctx, name, store.TokenNeedsReconnect, why); err != nil && !errors.Is(err, store.ErrNoToken) {
		return Token{}, err
	}
	m.o.Log.Warn("oauth connection needs to be connected again", "connection", name, "reason", why)
	return Token{}, fmt.Errorf("OAuth connection %q %w: %s", name, ErrNeedsReconnect, why)
}

// clientCredentials fetches a token for the client itself.
func (m *Manager) clientCredentials(ctx context.Context, name string, c config.OAuthConnection) (Token, error) {
	form := url.Values{"grant_type": {"client_credentials"}}
	if s := c.ScopeString(); s != "" {
		form.Set("scope", s)
	}
	for k, v := range c.Params {
		form.Set(k, v)
	}
	if c.Resource != "" {
		form.Set("resource", c.Resource)
	}
	tr, err := m.post(ctx, c, c.TokenURL, form)
	if err != nil {
		return Token{}, fmt.Errorf("OAuth connection %q: %w", name, err)
	}
	return m.save(ctx, name, tr, nil)
}

// Refresh renews a connection's token now.
func (m *Manager) Refresh(ctx context.Context, name string) error {
	c, err := m.connection(ctx, name)
	if err != nil {
		return err
	}
	l := m.lock(name)
	l.Lock()
	defer l.Unlock()
	if c.Grant == config.GrantClientCredentials {
		_, err = m.clientCredentials(ctx, name, c)
		return err
	}
	row, err := m.o.Store.Token(ctx, name)
	if errors.Is(err, store.ErrNoToken) {
		return fmt.Errorf("OAuth connection %q is %w", name, ErrNotConnected)
	}
	if err != nil {
		return err
	}
	_, err = m.refresh(ctx, name, c, row)
	return err
}

// Disconnect revokes the tokens where the provider supports it (RFC
// 7009) and forgets them. A failed revocation is reported but the
// tokens are forgotten anyway.
func (m *Manager) Disconnect(ctx context.Context, name string) error {
	row, err := m.o.Store.Token(ctx, name)
	if errors.Is(err, store.ErrNoToken) {
		return nil
	}
	if err != nil {
		return err
	}
	var revokeErr error
	box, berr := m.box()
	if c, cerr := m.connection(ctx, name); cerr == nil && berr == nil && c.RevokeURL != "" {
		for _, f := range []struct {
			sealed []byte
			hint   string
		}{{row.Refresh, "refresh_token"}, {row.Access, "access_token"}} {
			if len(f.sealed) == 0 {
				continue
			}
			tok, err := box.Open(f.sealed, sealContext(name, strings.TrimSuffix(f.hint, "_token")))
			if err != nil {
				continue
			}
			if err := m.revoke(ctx, c, string(tok), f.hint); err != nil && revokeErr == nil {
				revokeErr = err
			}
		}
	}
	if err := m.o.Store.DeleteToken(ctx, name); err != nil {
		return err
	}
	if revokeErr != nil {
		return fmt.Errorf("forgotten, but the provider's revocation failed: %w", revokeErr)
	}
	return nil
}

func (m *Manager) revoke(ctx context.Context, c config.OAuthConnection, token, hint string) error {
	form := url.Values{"token": {token}, "token_type_hint": {hint}}
	if c.TokenAuth == presets.AuthPost {
		form.Set("client_id", c.ClientID)
		if c.ClientSecret != "" {
			form.Set("client_secret", c.ClientSecret)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.RevokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.TokenAuth == presets.AuthBasic {
		req.SetBasicAuth(url.QueryEscape(c.ClientID), url.QueryEscape(c.ClientSecret))
	}
	resp, err := m.client().Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("revocation endpoint answered %d", resp.StatusCode)
	}
	return nil
}

// client is the HTTP client for the provider's endpoints: through the
// SSRF guard, no redirects (a token must not follow one elsewhere).
func (m *Manager) client() *http.Client {
	ssrf := m.o.Config().Security.SSRF
	id := strings.Join(ssrf.Allow, ",")
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.clients[id]; ok {
		return c
	}
	c := &http.Client{Timeout: 30 * time.Second, Transport: netguard.Transport(ssrf.Guard(false)),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	m.clients[id] = c
	return c
}
