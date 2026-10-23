// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package servers

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
	"github.com/promptgate-ai/promptgate/internal/netguard"
)

// Extras are what remote servers need beyond their own entry.
type Extras struct {
	// OAuth returns the authorizer of an OAuth connection; nil when
	// OAuth is unavailable (the request log is off).
	OAuth func(connection string) upstream.Authorizer
	// SSRF guards remote servers when SSRF.MCP is set.
	SSRF config.SSRF
}

// SetExtras applies new extras; remote servers reconnect when the SSRF
// settings change.
func (s *Set) SetExtras(x Extras) {
	s.mu.Lock()
	changed := !reflect.DeepEqual(x.SSRF, s.extras.SSRF)
	s.extras = x
	var closing []upstream.Conn
	if changed {
		for name, e := range s.servers {
			if !e.cfg.Stdio() {
				closing = append(closing, e.conn)
				e.conn = s.open(name, e.cfg, e.maxBytes)
			}
		}
	}
	s.mu.Unlock()
	for _, c := range closing {
		go func() { _ = c.Close() }()
	}
}

// errNoOAuth answers for servers whose connection can't get a token.
var errNoOAuth = errors.New("OAuth connections need the request log (logging.store), which is off")

type noOAuth struct{}

func (noOAuth) Authorization(context.Context) (string, error) { return "", errNoOAuth }
func (noOAuth) Rejected(string)                               {}

// remote returns the client and authorizer of a remote server. Called
// with s.mu held.
func (s *Set) remote(name string, sc config.MCPServer, origin string) (*http.Client, upstream.Authorizer) {
	var auth upstream.Authorizer
	if sc.OAuth != "" {
		conn := sc.OAuth
		if conn == config.OAuthAuto {
			conn = config.MCPConnection(name)
		}
		auth = noOAuth{}
		if s.extras.OAuth != nil {
			auth = s.extras.OAuth(conn)
		}
	}
	if s.extras.SSRF.MCP {
		id := origin + "|" + strings.Join(s.extras.SSRF.Allow, ",")
		c, ok := s.guarded[id]
		if !ok {
			c = &http.Client{Transport: netguard.Transport(s.extras.SSRF.Guard(false)),
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			s.guarded[id] = c
		}
		return c, auth
	}
	if s.clients != nil {
		return s.clients.Client(origin), auth
	}
	return nil, auth
}
