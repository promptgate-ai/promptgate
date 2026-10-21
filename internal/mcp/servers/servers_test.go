// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package servers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

func mcpConfig(servers map[string]config.MCPServer) config.MCP {
	return config.MCP{Servers: servers, Separator: "__", MaxResultBytes: 1 << 20}
}

func TestApplyKeepsUnchanged(t *testing.T) {
	s := New(nil, nil)
	defer s.Close()
	a := config.MCPServer{URL: "https://a.example/mcp"}
	b := config.MCPServer{URL: "https://b.example/mcp"}
	s.Apply(mcpConfig(map[string]config.MCPServer{"a": a, "b": b, "off": {URL: "https://c/", Disabled: true}}))
	if names := s.Names(); len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("names = %v", names)
	}
	before, _ := s.Get("a")
	beforeB, _ := s.Get("b")
	b.Timeout = config.Duration(time.Second)
	s.Apply(mcpConfig(map[string]config.MCPServer{"a": a, "b": b, "new": {URL: "https://n/"}}))
	after, _ := s.Get("a")
	afterB, _ := s.Get("b")
	if before.Conn != after.Conn {
		t.Error("an unchanged server must keep its connection")
	}
	if beforeB.Conn == afterB.Conn {
		t.Error("a changed server must get a new connection")
	}
	if _, ok := s.Get("new"); !ok || len(s.All()) != 3 {
		t.Errorf("all = %v", s.Names())
	}
	cfg := mcpConfig(map[string]config.MCPServer{"a": a})
	cfg.MaxResultBytes = 2 << 20 // a global change reaches every server
	s.Apply(cfg)
	if again, _ := s.Get("a"); again.Conn == after.Conn || len(s.Names()) != 1 {
		t.Errorf("max_result_bytes change / removal: %v", s.Names())
	}
}

func TestServerDescriptions(t *testing.T) {
	http := Server{Config: config.MCPServer{URL: "https://user:secret@mcp.example.com/v1?x=1"}}
	if http.Transport() != "http" || http.Target() != "https://mcp.example.com/v1?x=1" {
		t.Errorf("http = %s %s", http.Transport(), http.Target())
	}
	stdio := Server{Config: config.MCPServer{Command: "npx", Args: []string{"-y", "pkg"}}}
	if stdio.Transport() != "stdio" || stdio.Target() != "npx -y pkg" {
		t.Errorf("stdio = %s %s", stdio.Transport(), stdio.Target())
	}
}

// pages is a server that answers tools/list from canned pages.
type pages struct {
	pages map[string]string // cursor → result
	err   error
}

func (p *pages) Call(_ context.Context, method string, params jsontext.Value, _ upstream.CallOptions) (*mcp.Message, error) {
	if p.err != nil {
		return nil, p.err
	}
	var lp mcp.ListParams
	_ = json.Unmarshal(params, &lp)
	res, ok := p.pages[lp.Cursor]
	if !ok || method != mcp.MethodToolsList {
		return mcp.NewError(mcp.IntID(1), mcp.Errorf(mcp.CodeInvalidParams, "bad cursor")), nil
	}
	return mcp.NewResult(mcp.IntID(1), jsontext.Value(res))
}
func (p *pages) Info(context.Context) (upstream.Info, error) { return upstream.Info{}, nil }
func (p *pages) Close() error                                { return nil }

func (p *pages) State() upstream.State { return upstream.State{} }

func tool(name string) string {
	return fmt.Sprintf(`{"name":%q,"description":"d %s","inputSchema":{"type":"object"}}`, name, name)
}

func TestListTools(t *testing.T) {
	conn := &pages{pages: map[string]string{
		"":   `{"tools":[` + tool("list_issues") + `,` + tool("delete_repo") + `,{"description":"nameless"}],"nextCursor":"p2"}`,
		"p2": `{"tools":[` + tool("get_issue") + `]}`,
	}}
	srv := Server{Name: "gh", Conn: conn, Config: config.MCPServer{Tools: config.MCPTools{Deny: []string{"delete_*"}}}}
	tools, err := ListTools(context.Background(), srv)
	if err != nil || len(tools) != 2 || tools[0].Name != "list_issues" || tools[1].Name != "get_issue" || tools[1].Description != "d get_issue" {
		t.Fatalf("tools = %+v %v", tools, err)
	}
	// A server that hands back a cursor it gave before ends the walk.
	conn.pages["p2"] = `{"tools":[],"nextCursor":"p2"}`
	if _, err := ListTools(context.Background(), srv); err != nil {
		t.Errorf("cursor loop: %v", err)
	}
	conn.pages["p2"] = `{"tools":[],"nextCursor":"zz"}`
	if _, err := ListTools(context.Background(), srv); err == nil {
		t.Error("a server error must surface")
	}
	conn.err = errors.New("down")
	if _, err := ListTools(context.Background(), srv); err == nil {
		t.Error("a transport error must surface")
	}
}

func TestQualifiedNames(t *testing.T) {
	q := Qualified("git-hub", "get__issue", "__")
	if s, tl, ok := Split(q, "__"); !ok || s != "git-hub" || tl != "get__issue" {
		t.Errorf("split %q = %s %s %v", q, s, tl, ok)
	}
	for _, bad := range []string{"plain", "__tool", "server__"} {
		if _, _, ok := Split(bad, "__"); ok {
			t.Errorf("%q split", bad)
		}
	}
}
