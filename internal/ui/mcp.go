// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/oauth"
)

// MCPPanel lets the MCP pages show and steer the gateway's servers. The
// status never contacts a server; Tools may start a local program.
type MCPPanel interface {
	Status() []MCPStatus
	Tools(ctx context.Context, server string) ([]MCPTool, error)
	Restart(server string) error
}

// MCPStatus is one configured server as the gateway sees it.
type MCPStatus struct {
	Name, Transport, Target string
	Disabled, Connected     bool
	Era, Version, Error     string
	Tools                   int // in the list cache; -1 when not loaded
}

// MCPTool is one of a server's tools, by the server's own name.
type MCPTool struct{ Name, Description string }

type mcpPage struct {
	Servers                []MCPStatus
	GatewayURL             string
	EndpointTools, Control int // endpoints served as tools; keys with control
	Live                   bool
	Changed                map[string]int // per server, tools whose definition changed since pinned
}

func (u *UI) mcpList(w http.ResponseWriter, r *http.Request, s *session) {
	snap := u.opts.Snapshot()
	cfg := snap.Config
	p := mcpPage{GatewayURL: strings.TrimSuffix(u.opts.GatewayURL, "/") + cfg.Surfaces.MCPGateway.Mount, Live: u.opts.MCP != nil}
	if u.opts.MCP != nil {
		p.Servers = u.opts.MCP.Status()
		if pp, ok := u.opts.MCP.(MCPPins); ok {
			if pins, err := pp.Pins(r.Context(), ""); err == nil {
				for _, pin := range pins {
					if pin.Changed != nil {
						if p.Changed == nil {
							p.Changed = map[string]int{}
						}
						p.Changed[pin.Server]++
					}
				}
			}
		}
	} else {
		for name, sc := range cfg.MCP.Servers {
			p.Servers = append(p.Servers, MCPStatus{Name: name, Transport: transport(sc), Target: sc.URL + sc.Command, Disabled: sc.Disabled, Tools: -1})
		}
		sort.Slice(p.Servers, func(i, j int) bool { return p.Servers[i].Name < p.Servers[j].Name })
	}
	if cfg.MCP.EndpointTools() {
		for _, e := range snap.Endpoints.All() {
			if e.Config.AsTool() {
				p.EndpointTools++
			}
		}
	}
	for _, k := range cfg.Keys {
		if k.Control.Reads() && !k.Disabled {
			p.Control++
		}
	}
	u.render(w, r, s, http.StatusOK, "mcp", page{Title: "MCP servers", Active: "mcp", Data: p})
}

func transport(sc config.MCPServer) string {
	if sc.Stdio() {
		return "stdio"
	}
	return "http"
}

type mcpServerPage struct {
	Name       string
	Status     MCPStatus
	Definition string // the entry as YAML, secret values hidden
	Tools      []MCPTool
	Loaded     bool   // tools were asked for
	ToolsError string // why they couldn't be loaded
	Separator  string
	Notice     string
	Connection *oauth.Status // the OAuth connection's state, if the server uses one
	Pins       pinsSection
}

func (u *UI) mcpServer(w http.ResponseWriter, r *http.Request, s *session) {
	name := r.PathValue("name")
	cfg := u.opts.Snapshot().Config
	sc, ok := cfg.MCP.Servers[name]
	if !ok {
		u.notFound(w, r, s)
		return
	}
	p := mcpServerPage{Name: name, Separator: cfg.MCP.Separator, Definition: u.mcpDefinition(name),
		Status: MCPStatus{Name: name, Transport: transport(sc), Disabled: sc.Disabled, Tools: -1}}
	if u.opts.MCP != nil {
		for _, st := range u.opts.MCP.Status() {
			if st.Name == name {
				p.Status = st
			}
		}
		if r.URL.Query().Get("tools") == "1" && !sc.Disabled {
			p.Loaded = true
			tools, err := u.opts.MCP.Tools(r.Context(), name)
			if err != nil {
				p.ToolsError = err.Error()
			}
			p.Tools = tools
			for _, st := range u.opts.MCP.Status() { // the call connected it
				if st.Name == name {
					p.Status = st
				}
			}
		}
	}
	if conn := sc.OAuth; conn != "" {
		if conn == config.OAuthAuto {
			conn = config.MCPConnection(name)
		}
		p.Connection = &oauth.Status{Name: conn, State: oauth.StateNotConnected}
		if sts, err := u.oauthStatuses(r); err == nil {
			for _, st := range sts {
				if st.Name == conn {
					p.Connection = &st
				}
			}
		}
	}
	p.Pins = u.mcpPins(r.Context(), name, sc)
	switch r.URL.Query().Get("done") {
	case "accept":
		p.Notice = "Accepted: the new definition is the pinned one; a running gateway serves it within two seconds."
	case "restart":
		p.Notice = "Reconnected: the server's next call opens a new connection" + map[bool]string{true: " and starts the program again.", false: "."}[sc.Stdio()]
	}
	u.render(w, r, s, http.StatusOK, "mcp_server", page{Title: name, Active: "mcp", Data: p})
}

// mcpDefinition is a server's entry as the config file writes it — its
// ${ENV} references, not their values — with literal header and env
// values hidden.
func (u *UI) mcpDefinition(name string) string {
	_, d, err := u.fileDoc()
	if err != nil {
		return ""
	}
	n := d.Get("mcp", "servers", name)
	if n == nil {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i].Value; k != "headers" && k != "env" {
			continue
		}
		m := n.Content[i+1]
		for j := 1; j < len(m.Content); j += 2 {
			if v := m.Content[j]; !strings.Contains(v.Value, "${") {
				v.Value, v.Style = "•••", 0
			}
		}
	}
	b, err := yaml.Marshal(n)
	if err != nil {
		return ""
	}
	return string(b)
}

// mcpAction restarts, disables, enables or deletes a server.
func (u *UI) mcpAction(w http.ResponseWriter, r *http.Request, s *session) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if _, ok := u.opts.Snapshot().Config.MCP.Servers[name]; !ok {
		u.notFound(w, r, s)
		return
	}
	if action == "accept" {
		u.mcpAccept(w, r, s, name)
		return
	}
	if action == "restart" {
		if u.opts.MCP == nil {
			http.Error(w, "the gateway isn't running in this process", http.StatusConflict)
			return
		}
		if err := u.opts.MCP.Restart(name); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		u.audit(r, s.user, "mcp_restart", name)
		u.redirect(w, r, "/mcp/"+name+"?done=restart")
		return
	}
	path := []string{"mcp", "servers", name}
	var change func(*configedit.Doc) error
	switch action {
	case "disable":
		change = func(d *configedit.Doc) error { return d.Set(true, append(path, "disabled")...) }
	case "enable":
		change = func(d *configedit.Doc) error { d.Delete(append(path, "disabled")...); return nil }
	case "delete":
		change = func(d *configedit.Doc) error { d.Delete(path...); return nil }
	default:
		u.notFound(w, r, s)
		return
	}
	f, d, err := u.fileDoc()
	if err == nil {
		err = change(d)
	}
	var raw []byte
	if err == nil {
		raw, err = d.Bytes()
	}
	if err != nil {
		u.fail(w, "mcp "+action, err)
		return
	}
	if msg, status := u.saveFile(r, s, f.Path, f.Hash, raw, "mcp_"+action, name); msg != "" {
		http.Error(w, msg, status)
		return
	}
	if action == "delete" {
		u.redirect(w, r, "/mcp?done=deleted")
		return
	}
	u.redirect(w, r, "/mcp/"+name)
}
