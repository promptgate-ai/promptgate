// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
)

// fakePanel stands in for the running gateway.
type fakePanel struct {
	restarted []string
	loaded    bool
}

func (f *fakePanel) Status() []MCPStatus {
	docs := MCPStatus{Name: "docs", Transport: "http", Target: "https://docs.example/mcp", Tools: -1}
	if f.loaded {
		docs.Connected, docs.Era, docs.Version, docs.Tools = true, "modern", "2026-07-28", 2
	}
	return []MCPStatus{docs, {Name: "files", Transport: "stdio", Target: "npx server", Error: "exec: npx: not found", Tools: -1}}
}

func (f *fakePanel) Tools(_ context.Context, server string) ([]MCPTool, error) {
	if server == "files" {
		return nil, errors.New("exec: npx: not found")
	}
	f.loaded = true
	return []MCPTool{{"search", "Search the docs"}, {"fetch", "Fetch a page"}}, nil
}

func (f *fakePanel) Restart(server string) error {
	f.restarted = append(f.restarted, server)
	return nil
}

const mcpConfig = `mcp:
  servers:
    docs:
      url: https://docs.example/mcp   # the docs
      headers: { Authorization: "Bearer literal-secret", X-Team: "${TEAM}" }
    files:
      command: npx
      args: [server]
`

func TestMCPPages(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, mcpConfig)
	panel := &fakePanel{}
	h.u.opts.MCP = panel
	c := h.signIn("admin", testPassword)
	_, page := h.do("GET", "/mcp", c, nil)
	for _, want := range []string{`href="/mcp/docs"`, "not connected", "failing", "promptgate mcp setup claude-code --write", "/mcp</code>"} {
		if !strings.Contains(page, want) {
			t.Errorf("list lacks %q", want)
		}
	}
	if m := cspViolation.FindString(page); m != "" {
		t.Errorf("%q breaks the CSP", m)
	}
	_, page = h.do("GET", "/mcp/docs", c, nil)
	if !strings.Contains(page, "Load tools") || strings.Contains(page, "literal-secret") || !strings.Contains(page, "${TEAM}") {
		t.Errorf("detail before loading:\n%s", page)
	}
	_, page = h.do("GET", "/mcp/docs?tools=1", c, nil)
	if !strings.Contains(page, "docs__search") || !strings.Contains(page, "2026-07-28 · modern") {
		t.Errorf("detail with tools")
	}
	if _, page = h.do("GET", "/mcp/files?tools=1", c, nil); !strings.Contains(page, "npx: not found") {
		t.Error("a failing server shows why")
	}
	if res, _ := h.do("POST", "/mcp/docs/restart", c, url.Values{"csrf": {h.csrf(c)}}); res.Header.Get("Location") != "/mcp/docs?done=restart" ||
		len(panel.restarted) != 1 {
		t.Errorf("restart: %d %v", res.StatusCode, panel.restarted)
	}
	if res, _ := h.do("POST", "/mcp/files/disable", c, url.Values{"csrf": {h.csrf(c)}}); res.StatusCode != 303 || !h.snap.Config.MCP.Servers["files"].Disabled {
		t.Errorf("disable: %d", res.StatusCode)
	}
	h.do("POST", "/mcp/files/enable", c, url.Values{"csrf": {h.csrf(c)}})
	if h.snap.Config.MCP.Servers["files"].Disabled {
		t.Error("enable")
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "# the docs") {
		t.Errorf("comments survive:\n%s", got)
	}
	h.do("POST", "/mcp/files/delete", c, url.Values{"csrf": {h.csrf(c)}})
	if _, ok := h.snap.Config.MCP.Servers["files"]; ok {
		t.Error("delete")
	}
	if res, _ := h.do("GET", "/mcp/ghost", c, nil); res.StatusCode != 404 {
		t.Errorf("unknown server: %d", res.StatusCode)
	}
}

func TestMCPEditor(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, mcpConfig)
	c := h.signIn("admin", testPassword)
	_, page := h.do("GET", "/mcp/new", c, nil)
	if !strings.Contains(page, "EXAMPLE_TOKEN") {
		t.Fatal("a new server starts from the template")
	}
	base := baseRe.FindStringSubmatch(page)[1]
	f := url.Values{"csrf": {h.csrf(c)}, "base": {base}, "name": {"linear"}, "content": {"url: https://mcp.linear.app/mcp\ntimeout: 30s\n"}, "action": {"preview"}}
	if res, body := h.do("POST", "/mcp/new", c, f); res.StatusCode != 200 || !strings.Contains(body, "Review the changes") || !strings.Contains(body, "linear:") {
		t.Errorf("preview: %d", res.StatusCode)
	}
	f.Set("action", "save")
	if res, _ := h.do("POST", "/mcp/new", c, f); res.Header.Get("Location") != "/mcp/linear" {
		t.Fatalf("save: %d", res.StatusCode)
	}
	if h.snap.Config.MCP.Servers["linear"].URL != "https://mcp.linear.app/mcp" {
		t.Error("the gateway has the new server")
	}
	for content, want := range map[string]string{
		"url: x\ncommand: y\n": "url and command exclude each other",
		"- a\n":                "keys with values",
		"url: [":               "YAML:",
	} {
		page := mustPage(t, h, c, "/mcp/docs/edit")
		g := url.Values{"csrf": {h.csrf(c)}, "base": {baseRe.FindStringSubmatch(page)[1]}, "content": {content}, "action": {"save"}}
		if res, body := h.do("POST", "/mcp/docs/edit", c, g); res.StatusCode != 422 || !strings.Contains(body, want) {
			t.Errorf("%q: %d", content, res.StatusCode)
		}
	}
	page = mustPage(t, h, c, "/mcp/docs/edit")
	if !strings.Contains(page, "literal-secret") {
		t.Error("the editor shows the entry as written")
	}
	g := url.Values{"csrf": {h.csrf(c)}, "base": {baseRe.FindStringSubmatch(page)[1]}, "action": {"save"},
		"content": {"url: https://docs.example/mcp   # the docs\nheaders: { Authorization: \"Bearer ${DOCS_TOKEN}\" }\n"}}
	if res, _ := h.do("POST", "/mcp/docs/edit", c, g); res.StatusCode != 303 {
		t.Fatalf("edit: %d", res.StatusCode)
	}
	if got, _ := os.ReadFile(path); strings.Contains(string(got), "literal-secret") || !strings.Contains(string(got), "${DOCS_TOKEN}") {
		t.Errorf("file:\n%s", got)
	}
	n := url.Values{"csrf": {h.csrf(c)}, "base": {baseRe.FindStringSubmatch(mustPage(t, h, c, "/mcp/new"))[1]}, "name": {"docs"},
		"content": {"url: https://x/mcp\n"}, "action": {"save"}}
	if res, body := h.do("POST", "/mcp/new", c, n); res.StatusCode != 422 || !strings.Contains(body, "already") {
		t.Errorf("a taken name: %d", res.StatusCode)
	}
}
