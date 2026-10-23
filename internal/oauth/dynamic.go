// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// connection returns a configured connection, resolved — or, for
// "mcp:<server>", the one discovered for an MCP server with oauth: auto.
func (m *Manager) connection(ctx context.Context, name string) (config.OAuthConnection, error) {
	if server, ok := strings.CutPrefix(name, "mcp:"); ok {
		d, err := m.registered(ctx, server, "")
		if err != nil {
			return config.OAuthConnection{}, err
		}
		return d.connection(), nil
	}
	c, ok := m.o.Config().OAuth.Connections[name]
	if !ok || c.Disabled {
		return config.OAuthConnection{}, fmt.Errorf("%w %q", ErrUnknown, name)
	}
	return c.Resolve(), nil
}

// connection is a discovered client as a connection.
func (d discovered) connection() config.OAuthConnection {
	pkce := true
	return config.OAuthConnection{Grant: config.GrantAuthorizationCode, ClientID: d.ClientID, ClientSecret: d.ClientSecret,
		AuthorizeURL: d.AuthorizeURL, TokenURL: d.TokenURL, RefreshURL: d.TokenURL, RevokeURL: d.RevokeURL,
		TokenAuth: d.TokenAuth, PKCE: &pkce, Scopes: d.Scopes, Resource: d.Resource}
}

// autoServer returns the URL of an MCP server with oauth: auto.
func (m *Manager) autoServer(server string) (string, error) {
	sc, ok := m.o.Config().MCP.Servers[server]
	if !ok || sc.Disabled || sc.OAuth != config.OAuthAuto {
		return "", fmt.Errorf("%w %q (an MCP server with oauth: auto)", ErrUnknown, config.MCPConnection(server))
	}
	return sc.URL, nil
}

// registered returns the stored client of an auto server. With a redirect
// URI it discovers and registers one when there is none yet, or when
// the server or the redirect URI changed; without, a missing client
// means the server isn't connected yet.
func (m *Manager) registered(ctx context.Context, server, redirect string) (discovered, error) {
	name := config.MCPConnection(server)
	serverURL, err := m.autoServer(server)
	if err != nil {
		return discovered{}, err
	}
	box, err := m.box()
	if err != nil {
		return discovered{}, err
	}
	row, err := m.o.Store.Token(ctx, name)
	if err != nil && !errors.Is(err, store.ErrNoToken) {
		return discovered{}, err
	}
	var d discovered
	if len(row.Client) > 0 {
		raw, err := box.Open(row.Client, sealContext(name, "client"))
		if err == nil {
			err = json.Unmarshal(raw, &d)
		}
		if err == nil && d.ServerURL == serverURL && (redirect == "" || d.Redirect == redirect) {
			return d, nil
		}
	}
	if redirect == "" {
		return discovered{}, fmt.Errorf("OAuth connection %q is %w", name, ErrNotConnected)
	}
	if d, err = m.discover(ctx, serverURL, redirect); err != nil {
		return discovered{}, fmt.Errorf("MCP server %s: %w", server, err)
	}
	raw, _ := json.Marshal(d)
	// A new client starts without tokens: the old ones belong to the old one.
	if err := m.o.Store.SaveToken(ctx, store.OAuthToken{Connection: name, State: store.TokenRegistered,
		Client: box.Seal(raw, sealContext(name, "client")), ObtainedAt: m.o.Now()}); err != nil {
		return discovered{}, err
	}
	m.o.Log.Info("oauth client registered", "connection", name, "issuer", d.Issuer)
	return d, nil
}
