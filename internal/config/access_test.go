// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
)

func TestAccessLevelPermits(t *testing.T) {
	for _, c := range []struct {
		level AccessLevel
		class AccessClass
		want  bool
	}{
		{AccessRead, ClassRead, true}, {AccessRead, ClassWrite, false}, {AccessRead, ClassDelete, false},
		{AccessWrite, ClassWrite, true}, {AccessWrite, ClassDelete, false},
		{AccessFull, ClassDelete, true}, {"", ClassDelete, true},
	} {
		if got := c.level.Permits(c.class); got != c.want {
			t.Errorf("%q permits %s: %v", c.level, c.class, got)
		}
	}
}

func TestAPIClass(t *testing.T) {
	a := API{Classify: []APIRule{{Method: "post", Path: "/search", As: ClassRead}, {Path: "/admin/*", As: ClassDelete}}}
	for _, c := range []struct {
		method, path string
		want         AccessClass
	}{
		{"GET", "/x", ClassRead}, {"HEAD", "/x", ClassRead}, {"OPTIONS", "/", ClassRead},
		{"POST", "/x", ClassWrite}, {"PUT", "/x", ClassWrite}, {"PATCH", "/x", ClassWrite}, {"DELETE", "/x", ClassDelete},
		{"POST", "/search", ClassRead}, {"PUT", "/search", ClassWrite}, {"GET", "/admin/users", ClassDelete},
	} {
		if got := a.Class(c.method, c.path); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.method, c.path, got, c.want)
		}
	}
}

func TestValidateAccess(t *testing.T) {
	hash := "sha256:" + strings.Repeat("0", 64)
	for want, mutate := range map[string]func(*Config){
		`classify.x: "maybe" is not one of read, write, delete`: func(c *Config) {
			c.MCP.Servers["github"] = MCPServer{URL: "https://example.com/mcp", Classify: map[string]AccessClass{"x": "maybe"}}
		},
		`classify[0]: path "search" is not a pattern starting with /`: func(c *Config) {
			c.APIs["crm"] = API{URL: "https://crm.example.com", Query: APIQueryKeep, Classify: []APIRule{{Path: "search", As: ClassRead}}}
		},
		`classify[0]: as: "nope"`: func(c *Config) {
			c.APIs["crm"] = API{URL: "https://crm.example.com", Query: APIQueryKeep, Classify: []APIRule{{Path: "/x", As: "nope"}}}
		},
		`access: "tools" is not *, mcp:<server>`:                   func(c *Config) { c.Keys[0].Access = map[string]AccessLevel{"tools": AccessRead} },
		`access: api:crm: "admin" is not one of read, write, full`: func(c *Config) { c.Keys[0].Access = map[string]AccessLevel{"api:crm": "admin"} },
		`access: unknown MCP server "nope"`:                        func(c *Config) { c.Keys[0].Access = map[string]AccessLevel{"mcp:nope/x": AccessRead} },
		`access: unknown API "gone"`:                               func(c *Config) { c.Keys[0].Access = map[string]AccessLevel{"api:gone": AccessRead} },
	} {
		cfg := Default()
		cfg.MCP.Servers = map[string]MCPServer{"github": {URL: "https://example.com/mcp"}}
		cfg.APIs = map[string]API{"crm": {URL: "https://crm.example.com", Query: APIQueryKeep}}
		cfg.Keys = []Key{{Name: "a", Hash: hash}}
		mutate(cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q in %v", want, err)
		}
	}
	cfg := Default()
	cfg.MCP.Servers = map[string]MCPServer{"github": {URL: "https://example.com/mcp", Classify: map[string]AccessClass{"merge": ClassDelete}}}
	cfg.Keys = []Key{{Name: "a", Hash: hash, Access: map[string]AccessLevel{"*": AccessRead, "mcp:github/merge": AccessFull}}}
	if err := cfg.Validate(); err != nil {
		t.Errorf("valid: %v", err)
	}
}

func TestValidateToolSearch(t *testing.T) {
	for mode, ok := range map[string]bool{"": true, "off": true, "on": true, "auto": true, "sometimes": false} {
		cfg := Default()
		cfg.MCP.ToolSearch = mode
		err := cfg.Validate()
		if bad := err != nil && strings.Contains(err.Error(), "mcp.tool_search"); bad == ok {
			t.Errorf("%q: %v", mode, err)
		}
	}
}
