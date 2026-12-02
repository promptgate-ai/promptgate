// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"net/url"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func init() {
	register(tool{name: "config", desc: "The running configuration without secrets: providers (whether a key is set, never the key), " +
		"model aliases, MCP servers, limits, budgets, guardrails and mounts.",
		schema: `{"type":"object","properties":{}}`, run: configView})
	register(tool{name: "endpoints", desc: "The AI Gateway endpoints: model, variables, version, whether disabled or an MCP tool.",
		schema: `{"type":"object","properties":{}}`, run: endpointsView})
	register(tool{name: "keys", desc: "The pg_ keys with their restrictions — never their secrets.",
		schema: `{"type":"object","properties":{}}`, run: keysView})
}

func configView(_ context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return nil, err
	}
	snap := c.o.Snapshot()
	cfg := snap.Config
	type provider struct {
		Name      string `json:"name"`
		Type      string `json:"type"`
		BaseURL   string `json:"base_url"`
		ServerKey bool   `json:"server_key"`
	}
	providers := []provider{}
	for _, p := range snap.Providers.All() {
		providers = append(providers, provider{p.Name, p.Type, safeURL(p.BaseURL), p.HasServerKey()})
	}
	aliases := map[string]string{}
	for n, a := range snap.Aliases {
		aliases[n] = a.Provider.Name + ":" + a.Model
	}
	type server struct {
		Name      string `json:"name"`
		Transport string `json:"transport"`
		Target    string `json:"target"`
		Disabled  bool   `json:"disabled,omitzero"`
	}
	servers := []server{}
	for n, s := range cfg.MCP.Servers {
		sv := server{Name: n, Transport: "http", Target: safeURL(s.URL), Disabled: s.Disabled}
		if s.Stdio() {
			sv.Transport, sv.Target = "stdio", strings.TrimSpace(s.Command+" "+strings.Join(s.Args, " "))
		}
		servers = append(servers, sv)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	return map[string]any{
		"default_provider": snap.Providers.Default.Name,
		"auth_mode":        cfg.Auth.Mode,
		"providers":        providers,
		"models":           aliases,
		"mcp_servers":      servers,
		"mcp_endpoints":    cfg.MCP.EndpointTools(),
		"limits":           asYAML(cfg.Limits),
		"budgets":          asYAML(cfg.Budgets),
		"guardrails":       asYAML(cfg.Guardrails),
		"mounts": map[string]string{"ai_gateway": cfg.Surfaces.AIGateway.Mount, "mcp_gateway": cfg.Surfaces.MCPGateway.Mount,
			"api_gateway": cfg.Surfaces.APIGateway.Mount, "management": cfg.Surfaces.Management.Mount,
			"ui": cfg.UI.Mount},
	}, nil
}

// asYAML is v as the config file writes it: YAML names, rates as text.
func asYAML(v any) any {
	b, err := yaml.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if yaml.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// safeURL drops credentials and the query (where tokens hide).
func safeURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery = nil, ""
	return u.String()
}

func endpointsView(_ context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return nil, err
	}
	snap := c.o.Snapshot()
	type row struct {
		Name        string   `json:"name"`
		Model       string   `json:"model"`
		Description string   `json:"description,omitzero"`
		Version     string   `json:"version"`
		Input       string   `json:"input"` // variables, input_schema, messages
		Variables   []string `json:"variables,omitzero"`
		Disabled    bool     `json:"disabled,omitzero"`
		MCPTool     bool     `json:"mcp_tool"`
	}
	out := []row{}
	for _, e := range snap.Endpoints.All() {
		r := row{Name: e.Slug, Model: e.Config.Model, Description: e.Config.Description, Version: e.Version,
			Input: "variables", Disabled: e.Config.Disabled, MCPTool: snap.Config.MCP.EndpointTools() && e.Config.AsTool()}
		switch {
		case e.Input != nil:
			r.Input = "input_schema"
		case e.Messages:
			r.Input = "messages"
		}
		for _, v := range e.Vars {
			r.Variables = append(r.Variables, v.Name)
		}
		out = append(out, r)
	}
	return map[string]any{"endpoints": out}, nil
}

func keysView(_ context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return nil, err
	}
	cfg := c.o.Snapshot().Config
	fileKeys, _ := config.LoadKeysFile(cfg.KeysPath(c.o.ConfigPath))
	type row struct {
		Name      string                        `json:"name"`
		Source    string                        `json:"source"` // keys_file or config
		Providers []string                      `json:"providers,omitzero"`
		Endpoints []string                      `json:"endpoints,omitzero"`
		MCP       []string                      `json:"mcp,omitzero"`
		APIs      []string                      `json:"apis,omitzero"`
		Access    map[string]config.AccessLevel `json:"access,omitzero"`
		Approve   string                        `json:"approve,omitzero"`
		Control   string                        `json:"control,omitzero"`
		Users     string                        `json:"users,omitzero"`
		Disabled  bool                          `json:"disabled,omitzero"`
	}
	out := []row{}
	for _, k := range cfg.Keys {
		src := "config"
		if slices.ContainsFunc(fileKeys, func(f config.Key) bool { return f.Name == k.Name }) {
			src = "keys_file"
		}
		out = append(out, row{k.Name, src, k.Providers, k.Endpoints, k.MCP, k.APIs, k.Access, string(k.Approve), string(k.Control), string(k.Users), k.Disabled})
	}
	return map[string]any{"keys": out}, nil
}
