// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

// MCP defaults.
const (
	DefaultMCPMount       = "/mcp"
	DefaultMCPSeparator   = "__"
	DefaultMCPListTTL     = Duration(5 * time.Minute)
	DefaultMCPResultBytes = 4 << 20
)

// MCP configures the MCP gateway: the servers PromptGate puts behind
// one MCP endpoint, their tools named <server><separator><tool>.
type MCP struct {
	Servers map[string]MCPServer `yaml:"servers"`
	// Separator joins server and tool names; default "__".
	Separator string `yaml:"separator"`
	// ListTTL caches tools, prompts and resources lists; a server's own
	// shorter ttlMs wins. Default 5m.
	ListTTL Duration `yaml:"list_ttl"`
	// MaxResultBytes bounds one message from a server; default 4 MiB.
	MaxResultBytes int64 `yaml:"max_result_bytes"`
	// Endpoints serves the AI Gateway endpoints as tools named
	// endpoint<separator><slug>; on unless false.
	Endpoints *bool `yaml:"endpoints,omitempty"`
	// ToolSearch offers agents two tools — find and call — instead of
	// every tool: off (default), on, or auto (above ToolSearchAuto tools).
	ToolSearch string `yaml:"tool_search,omitempty"`
}

// Tool search modes, and the list size from which auto searches.
const (
	ToolSearchOff  = "off"
	ToolSearchOn   = "on"
	ToolSearchAuto = "auto"
	ToolSearchMin  = 40
)

// MCPEndpoints is the name endpoint tools appear under, like a server;
// no server may take it.
const MCPEndpoints = "endpoint"

// MCPControl is where PromptGate's own tools appear, like a server.
const MCPControl = "promptgate"

// EndpointTools reports whether endpoints are served as tools.
func (m MCP) EndpointTools() bool { return m.Endpoints == nil || *m.Endpoints }

// MCPServer is one server: remote over Streamable HTTP (url) or a local
// program PromptGate starts and talks to over stdio (command).
type MCPServer struct {
	URL string `yaml:"url,omitempty" json:"url,omitempty"`
	// Headers go with every HTTP request, e.g. Authorization with a
	// ${ENV} reference. Never logged.
	Headers map[string]string `yaml:"headers,omitempty" json:"-"`
	// OAuth names the connection (oauth.connections) whose access token
	// goes to the server as Authorization.
	OAuth string `yaml:"oauth,omitempty" json:"oauth,omitempty"`

	Command string   `yaml:"command,omitempty" json:"command,omitempty"`
	Args    []string `yaml:"args,omitempty" json:"args,omitempty"`
	// Env is the program's environment besides PATH, HOME and similar
	// basics; nothing else is inherited from PromptGate.
	Env map[string]string `yaml:"env,omitempty" json:"-"`
	Dir string            `yaml:"dir,omitempty" json:"dir,omitempty"`
	// Start is lazy (on first use, default) or eager (with the gateway).
	Start string `yaml:"start,omitempty" json:"start,omitempty"`
	// IdleStop stops an unused program after this long; 0 keeps it.
	IdleStop Duration `yaml:"idle_stop,omitempty" json:"idle_stop,omitempty"`

	// Timeout bounds one call; default 60s.
	Timeout Duration `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Tools   MCPTools `yaml:"tools,omitempty" json:"tools,omitzero"`
	// Classify says what tools do — read, write or delete — where the
	// server's own annotations are missing or wrong.
	Classify map[string]AccessClass `yaml:"classify,omitempty" json:"classify,omitempty"`
	// Pin watches tool definitions for changes after they were first
	// seen: "log" (default) reports a change, "on" also withholds the
	// changed tool until it is accepted, "off" doesn't watch.
	Pin string `yaml:"pin,omitempty" json:"pin,omitempty"`
	// Disabled keeps the entry but serves nothing from it.
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`
}

// Server start modes.
const (
	MCPStartLazy  = "lazy"
	MCPStartEager = "eager"
)

// MCPTools filters a server's tools by their own (unprefixed) names.
// Patterns use path.Match syntax: "list_*". Deny wins over allow; an
// empty allow list allows every tool.
type MCPTools struct {
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Deny  []string `yaml:"deny,omitempty" json:"deny,omitempty"`
}

// Allowed reports whether a tool passes the filter.
func (t MCPTools) Allowed(tool string) bool {
	for _, p := range t.Deny {
		if ok, _ := path.Match(p, tool); ok {
			return false
		}
	}
	if len(t.Allow) == 0 {
		return true
	}
	for _, p := range t.Allow {
		if ok, _ := path.Match(p, tool); ok {
			return true
		}
	}
	return false
}

// Stdio reports whether PromptGate starts the server itself.
func (s MCPServer) Stdio() bool { return s.Command != "" }

func (m *MCP) applyDefaults() {
	if m.Separator == "" {
		m.Separator = DefaultMCPSeparator
	}
	if m.ListTTL == 0 {
		m.ListTTL = DefaultMCPListTTL
	}
	if m.MaxResultBytes == 0 {
		m.MaxResultBytes = DefaultMCPResultBytes
	}
	for name, s := range m.Servers {
		if s.Command != "" && s.Start == "" {
			s.Start = MCPStartLazy
			m.Servers[name] = s
		}
	}
}

var (
	mcpServerName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	// Tool names: letters, digits, _ - . (the spec's recommended set).
	mcpToolChars = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	headerToken  = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
)

func (c *Config) validateMCP() []error {
	m := c.MCP
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if !mcpToolChars.MatchString(m.Separator) || len(m.Separator) > 4 {
		add("mcp.separator: %q must be 1–4 of letters, digits, _ - .", m.Separator)
	}
	if m.ListTTL < 0 || m.MaxResultBytes < 0 {
		add("mcp.list_ttl, mcp.max_result_bytes: must not be negative")
	}
	switch m.ToolSearch {
	case "", ToolSearchOff, ToolSearchOn, ToolSearchAuto:
	default:
		add("mcp.tool_search: %q is not one of off, on, auto", m.ToolSearch)
	}
	for _, name := range sortedKeys(m.Servers) {
		where := "mcp.servers." + name
		if !mcpServerName.MatchString(name) {
			add("%s: name must be lowercase letters, digits or '-' (max 32)", where)
		} else if name == MCPEndpoints || name == MCPControl {
			add("%s: %q is reserved for PromptGate's own tools; name the server differently", where, name)
		} else if strings.Contains(name, m.Separator) {
			add("%s: name must not contain the separator %q", where, m.Separator)
		}
		for _, err := range m.Servers[name].validate() {
			add("%s: %w", where, err)
		}
		if err := c.checkOAuthRef(m.Servers[name].OAuth, m.Servers[name].Headers, true); err != nil {
			add("%s: %w", where, err)
		}
	}
	errs = append(errs, c.validateMCPRefs()...)
	return errs
}

func (s MCPServer) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	switch {
	case s.URL == "" && s.Command == "":
		add("needs url (remote server) or command (local program)")
	case s.URL != "" && s.Command != "":
		add("url and command exclude each other")
	case s.URL != "":
		if u, err := url.Parse(s.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			add("url %q must be an absolute http(s) URL", s.URL)
		}
		if len(s.Args) > 0 || len(s.Env) > 0 || s.Dir != "" || s.Start != "" || s.IdleStop != 0 {
			add("args, env, dir, start and idle_stop are for local programs (command)")
		}
		for h := range s.Headers {
			if !headerToken.MatchString(h) {
				add("headers: %q is not a header name", h)
			}
		}
	default:
		if len(s.Headers) > 0 || s.OAuth != "" {
			add("headers and oauth are for remote servers (url); pass a program secrets via env")
		}
		if s.Start != MCPStartLazy && s.Start != MCPStartEager {
			add("start: %q is not one of lazy, eager", s.Start)
		}
		for k := range s.Env {
			if k == "" || strings.ContainsAny(k, "=\x00") {
				add("env: %q is not a variable name", k)
			}
		}
	}
	if s.Timeout < 0 || s.IdleStop < 0 {
		add("timeout, idle_stop: must not be negative")
	}
	for _, p := range append(append([]string(nil), s.Tools.Allow...), s.Tools.Deny...) {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			add("tools: %q is not a tool name or pattern", p)
		}
	}
	for _, t := range sortedKeys(s.Classify) {
		if err := s.Classify[t].Validate(); err != nil {
			add("classify.%s: %v", t, err)
		}
	}
	switch s.Pin {
	case "", PinOff, PinLog, PinOn:
	default:
		add("pin: %q is not off, log or on", s.Pin)
	}
	return errs
}

// validateMCPRefs checks that keys, limits and guardrails name servers
// that exist: "server" or "server/tool".
func (c *Config) validateMCPRefs() []error {
	var errs []error
	check := func(where, ref string, toolOK bool) {
		server, tool, hasTool := strings.Cut(ref, "/")
		if server == MCPEndpoints {
			switch {
			case !toolOK || !strings.HasPrefix(where, "keys["):
				errs = append(errs, fmt.Errorf("%s: endpoint tools follow limits.endpoints and guardrails.endpoints of their endpoint", where))
			case hasTool:
				if _, ok := c.Endpoints[tool]; !ok {
					errs = append(errs, fmt.Errorf("%s: unknown endpoint %q", where, tool))
				}
			}
			return
		}
		switch {
		case hasTool && !toolOK:
			errs = append(errs, fmt.Errorf("%s: %q must name a server, not a tool", where, ref))
		case hasTool && (tool == "" || !mcpToolChars.MatchString(tool)):
			errs = append(errs, fmt.Errorf("%s: %q: tool name after / is not valid", where, ref))
		}
		if _, ok := c.MCP.Servers[server]; !ok {
			errs = append(errs, fmt.Errorf("%s: unknown MCP server %q", where, server))
		}
	}
	for i, k := range c.Keys {
		for _, ref := range k.MCP {
			check(fmt.Sprintf("keys[%d] (%s): mcp", i, k.Name), ref, true)
		}
		for _, ref := range sortedKeys(k.Access) {
			if rest, ok := strings.CutPrefix(ref, "mcp:"); ok && checkAccessRef(ref) == nil {
				check(fmt.Sprintf("keys[%d] (%s): access", i, k.Name), rest, true)
			}
		}
	}
	for _, ref := range sortedKeys(c.Limits.MCP) {
		if ref != AnyLimit {
			check("limits.mcp."+ref, ref, true)
		}
	}
	for _, ref := range sortedKeys(c.Guardrails.MCP) {
		check("guardrails.mcp."+ref, ref, false)
	}
	return errs
}

// MCPToolRef splits "server/tool"; tool is empty for a whole server.
func MCPToolRef(ref string) (server, tool string) {
	server, tool, _ = strings.Cut(ref, "/")
	return server, tool
}
