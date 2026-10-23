// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package servers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
	"github.com/promptgate-ai/promptgate/internal/netguard"
)

type staticAuth string

func (a staticAuth) Authorization(context.Context) (string, error) { return string(a), nil }
func (staticAuth) Rejected(string)                                 {}

func TestExtras(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		if got == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(srv.Close)
	s := New(nil, nil)
	defer s.Close()
	s.SetExtras(Extras{OAuth: func(conn string) upstream.Authorizer { return staticAuth("Bearer for-" + conn) }})
	s.Apply(mcpConfig(map[string]config.MCPServer{"a": {URL: srv.URL, OAuth: "jira"}, "plain": {URL: srv.URL}}))
	a, _ := s.Get("a")
	_, _ = a.Conn.Info(context.Background())
	if got != "Bearer for-jira" {
		t.Errorf("Authorization = %q", got)
	}
	// Without the token store the request goes out bare; the server's
	// 401 then says why there is no token.
	off := New(nil, nil)
	defer off.Close()
	off.Apply(mcpConfig(map[string]config.MCPServer{"a": {URL: srv.URL, OAuth: "jira"}}))
	oa, _ := off.Get("a")
	if _, err := oa.Conn.Info(context.Background()); !errors.Is(err, upstream.ErrUnauthorized) || !strings.Contains(err.Error(), "logging.store") {
		t.Errorf("no store: %v", err)
	}
	// security.ssrf.mcp: the loopback server is refused, and a changed
	// setting reconnects at once.
	before, _ := s.Get("plain")
	s.SetExtras(Extras{SSRF: config.SSRF{MCP: true}})
	p, _ := s.Get("plain")
	if p.Conn == before.Conn {
		t.Error("an SSRF change must reconnect remote servers")
	}
	if _, err := p.Conn.Info(context.Background()); !netguard.IsBlocked(err) {
		t.Errorf("loopback with ssrf.mcp: %v", err)
	}
	s.SetExtras(Extras{SSRF: config.SSRF{MCP: true, Allow: []string{"127.0.0.1"}}})
	p, _ = s.Get("plain")
	if _, err := p.Conn.Info(context.Background()); netguard.IsBlocked(err) {
		t.Errorf("allowlisted: %v", err)
	}
}
