// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Connection states shown to people.
const (
	StateConnected      = "connected"
	StateNotConnected   = "not connected"
	StateNeedsReconnect = "needs reconnect"
	StateMachine        = "client credentials"
	StateDisabled       = "disabled"
)

// Status is what a person sees of one connection — never a token.
type Status struct {
	Name       string    `json:"name"`
	Preset     string    `json:"preset,omitzero"`
	Grant      string    `json:"grant"`
	State      string    `json:"state"`
	Scope      string    `json:"scope,omitzero"`
	ExpiresAt  time.Time `json:"expires_at,omitzero"` // zero: unknown or no token
	ObtainedAt time.Time `json:"obtained_at,omitzero"`
	Error      string    `json:"error,omitzero"`  // why a reconnect is needed
	Orphan     bool      `json:"orphan,omitzero"` // a stored token whose connection left the config
}

// Statuses lists every configured connection, and stored tokens whose
// connection is gone (oauth prune deletes them).
func Statuses(ctx context.Context, full *config.Config, s *store.OAuthStore) ([]Status, error) {
	cfg := full.OAuth
	rows, err := s.Tokens(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]store.OAuthToken{}
	for _, r := range rows {
		byName[r.Connection] = r
	}
	var out []Status
	for _, name := range slices.Sorted(maps.Keys(cfg.Connections)) {
		c := cfg.Connections[name].Resolve()
		st := Status{Name: name, Preset: c.Preset, Grant: c.Grant, State: StateNotConnected}
		r, ok := byName[name]
		switch {
		case c.Disabled:
			st.State = StateDisabled
		case ok && r.State == store.TokenNeedsReconnect:
			st.State, st.Error = StateNeedsReconnect, r.Error
		case ok:
			st.State = StateConnected
		case c.Grant == config.GrantClientCredentials:
			st.State = StateMachine
		}
		if ok {
			st.Scope, st.ExpiresAt, st.ObtainedAt = r.Scope, r.ExpiresAt, r.ObtainedAt
		}
		out = append(out, st)
		delete(byName, name)
	}
	for _, server := range slices.Sorted(maps.Keys(full.MCP.Servers)) {
		sc := full.MCP.Servers[server]
		if sc.OAuth != config.OAuthAuto {
			continue
		}
		name := config.MCPConnection(server)
		st := Status{Name: name, Preset: "discovered", Grant: config.GrantAuthorizationCode, State: StateNotConnected}
		if r, ok := byName[name]; ok {
			switch {
			case r.State == store.TokenNeedsReconnect:
				st.State, st.Error = StateNeedsReconnect, r.Error
			case len(r.Access) > 0:
				st.State = StateConnected
			}
			st.Scope, st.ExpiresAt = r.Scope, r.ExpiresAt
			if len(r.Access) > 0 {
				st.ObtainedAt = r.ObtainedAt
			}
		}
		if sc.Disabled {
			st.State = StateDisabled
		}
		out = append(out, st)
		delete(byName, name)
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		r := byName[name]
		out = append(out, Status{Name: name, State: StateConnected, Orphan: true, Scope: r.Scope, ExpiresAt: r.ExpiresAt, ObtainedAt: r.ObtainedAt})
	}
	return out, nil
}

// Statuses lists the connections as Statuses does, from the manager's
// live config and store.
func (m *Manager) Statuses(ctx context.Context) ([]Status, error) {
	return Statuses(ctx, m.o.Config(), m.o.Store)
}
