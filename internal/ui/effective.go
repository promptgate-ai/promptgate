// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
)

// effective is what applies to one combination of key, endpoint, model
// alias and end user — the cascade resolved.
type effective struct {
	Key, Endpoint, Model, User string
	MCP                        string // an MCP server: a call through the MCP gateway
	Keys, Endpoints, Models    []string
	MCPServers                 []string
	Facts                      [][2]string
	Limits, Budgets            []appliedRule
	Guards                     []appliedGuard
	Merged                     string
	Problem                    string
}

// appliedRule is one limit or budget that applies, and where it comes
// from: the name's own entry, or "*".
type appliedRule struct{ Scope, Entry, Value, Used string }

// appliedGuard is one guard of the merged rules, with the levels that
// set it, in the order they are layered.
type appliedGuard struct{ Name, From string }

func (u *UI) effectivePage(w http.ResponseWriter, r *http.Request, s *session) {
	snap := u.opts.Snapshot()
	cfg := snap.Config
	q := r.URL.Query()
	e := effective{Key: q.Get("key"), Endpoint: q.Get("endpoint"), Model: q.Get("model"), User: strings.TrimSpace(q.Get("user")),
		MCP: q.Get("mcp")}
	for n := range cfg.MCP.Servers {
		e.MCPServers = append(e.MCPServers, n)
	}
	slices.Sort(e.MCPServers)
	for _, k := range cfg.Keys {
		e.Keys = append(e.Keys, k.Name)
	}
	for _, ep := range snap.Endpoints.All() {
		e.Endpoints = append(e.Endpoints, ep.Slug)
	}
	for n := range snap.Aliases {
		e.Models = append(e.Models, n)
	}
	slices.Sort(e.Models)
	if e.MCP != "" {
		u.effectiveMCP(&e, cfg)
		u.render(w, r, s, http.StatusOK, "effective", page{Title: "What applies", Active: "guardrails", Data: e})
		return
	}
	if ep, ok := snap.Endpoints.Get(e.Endpoint); ok && e.Model == "" {
		e.Model = ep.Config.Model // the endpoint's model decides
	}
	provider := ""
	if a, ok := snap.Aliases[e.Model]; ok {
		provider = a.Provider.Name
		e.Facts = append(e.Facts, [2]string{"Model", fmt.Sprintf("%s → %s:%s", a.Name, a.Provider.Name, a.Model)})
		for _, f := range a.Fallbacks {
			e.Facts = append(e.Facts, [2]string{"Fallback", f.Provider.Name + ":" + f.Model})
		}
	} else if p, _, ok := strings.Cut(e.Model, ":"); ok {
		provider = p
	}
	if e.Key != "" {
		i := slices.IndexFunc(cfg.Keys, func(k config.Key) bool { return k.Name == e.Key })
		if i < 0 {
			e.Problem = "There is no key " + e.Key + "."
		} else {
			k := cfg.Keys[i]
			e.Facts = append(e.Facts, [2]string{"Key", map[bool]string{true: "disabled — every request gets 401", false: "active"}[k.Disabled]},
				[2]string{"Providers", allOr(k.Providers)}, [2]string{"Endpoints", allOr(k.Endpoints)}, [2]string{"End user ids", usersPolicy(k.Users)})
			if provider != "" && len(k.Providers) > 0 && !slices.Contains(k.Providers, provider) {
				e.Problem = "This key may not use " + provider + ": requests get 403."
			}
			if e.Endpoint != "" && len(k.Endpoints) > 0 && !slices.Contains(k.Endpoints, e.Endpoint) {
				e.Problem = "This key may not call " + e.Endpoint + ": requests get 403."
			}
		}
	}
	names := map[string]string{"keys": e.Key, "models": e.Model, "providers": provider, "endpoints": e.Endpoint, "users": e.User}
	l := cfg.Limits
	for _, sc := range []struct {
		key string
		m   map[string]config.Limit
	}{{"keys", l.Keys}, {"users", l.Users}, {"models", l.Models}, {"providers", l.Providers}, {"endpoints", l.Endpoints}} {
		if lim, entry, ok := applying(sc.m, names[sc.key]); ok {
			v := lim.Requests.String()
			if lim.Burst > 0 {
				v += fmt.Sprintf(", burst %d", lim.Burst)
			}
			e.Limits = append(e.Limits, appliedRule{Scope: sc.key, Entry: entry, Value: v})
		}
	}
	if err := u.effectiveBudgets(r, &e, names); err != nil {
		u.fail(w, "effective", err)
		return
	}
	u.effectiveGuards(&e, cfg.Guardrails)
	u.render(w, r, s, http.StatusOK, "effective", page{Title: "What applies", Active: "guardrails", Data: e})
}

// applying finds the entry that applies to name: its own, else "*".
func applying[T any](m map[string]T, name string) (T, string, bool) {
	if name != "" {
		if v, ok := m[name]; ok {
			return v, name, true
		}
	}
	if v, ok := m[config.AnyLimit]; ok && name != "" {
		return v, "* (every name)", true
	}
	var zero T
	return zero, "", false
}

func (u *UI) effectiveBudgets(r *http.Request, e *effective, names map[string]string) error {
	lines, err := budget.Status(r.Context(), u.opts.Requests, u.opts.Snapshot().Config, u.now(), 0)
	if err != nil {
		return err
	}
	for _, l := range lines {
		want := names[l.Scope+"s"]
		if l.Scope == "user" {
			if want == "" || !strings.HasSuffix(l.Name, "/"+want) && l.Name != want {
				continue
			}
		} else if l.Scope != "total" && l.Name != want {
			continue
		}
		used := usd(l.Used)
		limit := usd(l.Limit)
		if !strings.HasSuffix(l.Field, "_usd") {
			used, limit = count(int64(l.Used)), count(int64(l.Limit))
		}
		e.Budgets = append(e.Budgets, appliedRule{Scope: l.Scope, Entry: or(l.Name, "the gateway"), Value: l.Field + " " + limit,
			Used: fmt.Sprintf("%s (%s)", used, percent(l.Share()))})
	}
	return nil
}

// effectiveMCP is what applies to a call through the MCP gateway: the
// key's MCP access, limits.mcp of the server, and the guardrails
// layered global → server → key. Model, endpoint and user don't apply.
func (u *UI) effectiveMCP(e *effective, cfg *config.Config) {
	sc, ok := cfg.MCP.Servers[e.MCP]
	if !ok {
		e.Problem = "There is no MCP server " + e.MCP + "."
		return
	}
	e.Facts = append(e.Facts, [2]string{"MCP server", map[bool]string{true: "disabled — its tools are not served", false: "active"}[sc.Disabled]},
		[2]string{"Content roles", "arguments count as assistant, results as tool"})
	if e.Key != "" {
		if i := slices.IndexFunc(cfg.Keys, func(k config.Key) bool { return k.Name == e.Key }); i >= 0 {
			k := cfg.Keys[i]
			level := (&auth.Key{Access: k.Access}).Level("mcp:" + e.MCP)
			e.Facts = append(e.Facts, [2]string{"Key MCP access", allOr(k.MCP)},
				[2]string{"Key access level", string(level) + map[bool]string{true: " (single tools may differ)", false: ""}[hasToolLevels(k.Access, e.MCP)]})
			uses := len(k.MCP) == 0 || slices.ContainsFunc(k.MCP, func(m string) bool { return m == e.MCP || strings.HasPrefix(m, e.MCP+"/") })
			if !uses {
				e.Problem = "This key may not use " + e.MCP + ": agents with it don't see its tools."
			}
		} else {
			e.Problem = "There is no key " + e.Key + "."
		}
	}
	if lim, entry, ok := applying(cfg.Limits.MCP, e.MCP); ok {
		e.Limits = append(e.Limits, appliedRule{Scope: "mcp", Entry: entry, Value: lim.Requests.String()})
	}
	for name, lim := range cfg.Limits.MCP {
		if strings.HasPrefix(name, e.MCP+"/") {
			e.Limits = append(e.Limits, appliedRule{Scope: "mcp tool", Entry: name, Value: lim.Requests.String()})
		}
	}
	slices.SortFunc(e.Limits, func(a, b appliedRule) int { return strings.Compare(a.Entry, b.Entry) })
	g := cfg.Guardrails
	u.layerGuards(e, []guardLayer{{"every request", g.Rules}, {"MCP server " + e.MCP, g.MCP[e.MCP]}, {"key " + e.Key, g.Keys[e.Key]}})
}

// guardLayer is one level of guardrails, named for the page.
type guardLayer struct {
	name  string
	rules config.GuardRules
}

// effectiveGuards layers the guardrails like the gateway does — global,
// alias, endpoint, key — and notes where each guard's settings come from.
func (u *UI) effectiveGuards(e *effective, g config.Guardrails) {
	u.layerGuards(e, []guardLayer{{"every request", g.Rules}, {"alias " + e.Model, g.Models[e.Model]},
		{"endpoint " + e.Endpoint, g.Endpoints[e.Endpoint]}, {"key " + e.Key, g.Keys[e.Key]}})
}

func (u *UI) layerGuards(e *effective, layers []guardLayer) {
	var rules []config.GuardRules
	from := map[string][]string{}
	for _, l := range layers {
		rules = append(rules, l.rules)
		for name := range l.rules {
			from[name] = append(from[name], l.name)
		}
	}
	merged := config.Merge(rules...)
	names := make([]string, 0, len(merged))
	for n := range merged {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		e.Guards = append(e.Guards, appliedGuard{Name: n, From: strings.Join(from[n], " → ")})
	}
	if len(merged) > 0 {
		var b strings.Builder
		enc := yaml.NewEncoder(&b)
		enc.SetIndent(2)
		_ = enc.Encode(merged)
		e.Merged = b.String()
	}
}

// hasToolLevels reports access entries for single tools of a server.
func hasToolLevels(access map[string]config.AccessLevel, server string) bool {
	for ref := range access {
		if strings.HasPrefix(ref, "mcp:"+server+"/") {
			return true
		}
	}
	return false
}
