// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
)

var (
	limitScopes  = []string{"keys", "users", "endpoints", "models", "providers", "mcp", "apis"}
	budgetScopes = []string{"total", "keys", "providers", "users", "endpoints"}
)

func init() {
	name := `{"type":"string","description":"the endpoint's name"}`
	register(tool{name: "endpoint_disable", write: true, desc: "Disable an AI Gateway endpoint: it answers 404 until enabled.",
		schema: `{"type":"object","required":["name"],"properties":{"name":` + name + `}}`, run: endpointToggle(true)})
	register(tool{name: "endpoint_enable", write: true, desc: "Enable a disabled AI Gateway endpoint.",
		schema: `{"type":"object","required":["name"],"properties":{"name":` + name + `}}`, run: endpointToggle(false)})
	register(tool{name: "endpoint_update", write: true,
		desc: "Change an endpoint's model, description, system prompt or template; fields left out stay as they are.",
		schema: `{"type":"object","required":["name"],"properties":{"name":` + name + `,"model":{"type":"string"},` +
			`"description":{"type":"string"},"system":{"type":"string"},"template":{"type":"string"}}}`,
		run: endpointUpdate})
	register(tool{name: "limit_set", write: true, desc: `Set a rate limit, e.g. scope keys, name "*", requests 60/m.`,
		schema: `{"type":"object","required":["scope","name","requests"],"properties":{` +
			`"scope":{"type":"string","enum":["keys","users","endpoints","models","providers","mcp","apis"]},` +
			`"name":{"type":"string","description":"the key, user, endpoint, alias, provider or MCP server (or server/tool); * for all"},` +
			`"requests":{"type":"string","description":"N/period, e.g. 60/m, 1000/h"},"burst":{"type":"integer","minimum":1}}}`,
		run: limitSet})
	register(tool{name: "limit_remove", write: true, desc: "Remove a rate limit.",
		schema: `{"type":"object","required":["scope","name"],"properties":{` +
			`"scope":{"type":"string","enum":["keys","users","endpoints","models","providers","mcp","apis"]},"name":{"type":"string"}}}`,
		run: limitRemove})
	register(tool{name: "budget_set", write: true,
		desc: "Set budget caps; fields left out stay, 0 removes one. Scope total has no name.",
		schema: `{"type":"object","required":["scope"],"properties":{` +
			`"scope":{"type":"string","enum":["total","keys","providers","users","endpoints"]},"name":{"type":"string"},` +
			`"daily_usd":{"type":"number","minimum":0},"monthly_usd":{"type":"number","minimum":0},` +
			`"daily_tokens":{"type":"integer","minimum":0},"monthly_tokens":{"type":"integer","minimum":0}}}`,
		run: budgetSet})
}

// locate finds where an endpoint is defined: its own file in the
// endpoints directory, or inline in the config.
func (c *Control) locate(name string) (path string, at []string, err error) {
	cfg := c.o.Snapshot().Config
	if _, ok := cfg.Endpoints[name]; !ok {
		return "", nil, notFound{fmt.Errorf("no endpoint named %q", name)}
	}
	dir := cfg.EndpointsPath(c.o.ConfigPath)
	for _, ext := range []string{".yaml", ".yml"} {
		if f := filepath.Join(dir, name+ext); fileExists(f) {
			return f, nil, nil
		}
	}
	return c.o.ConfigPath, []string{"endpoints", name}, nil
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func endpointToggle(disable bool) func(context.Context, *Control, Caller, jsontext.Value) (any, error) {
	return func(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
		var a struct{ Name string }
		if err := decode(args, &a); err != nil {
			return nil, err
		}
		path, at, err := c.locate(a.Name)
		if err != nil {
			return nil, err
		}
		action := map[bool]string{true: "endpoint_disable", false: "endpoint_enable"}[disable]
		err = c.editConfig(ctx, who, path, func(d *configedit.Doc) error {
			if !disable {
				d.Delete(append(at, "disabled")...)
				return nil
			}
			return d.Set(true, append(at, "disabled")...)
		}, action, a.Name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": a.Name, "disabled": disable}, nil
	}
}

func endpointUpdate(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct {
		Name                                 string
		Model, Description, System, Template *string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	path, at, err := c.locate(a.Name)
	if err != nil {
		return nil, err
	}
	var changed []string
	err = c.editConfig(ctx, who, path, func(d *configedit.Doc) error {
		for _, f := range []struct {
			key string
			v   *string
		}{{"model", a.Model}, {"description", a.Description}, {"system", a.System}, {"template", a.Template}} {
			switch {
			case f.v == nil:
				continue
			case *f.v == "" && f.key != "model":
				d.Delete(append(at, f.key)...)
			default:
				if err := d.Set(*f.v, append(at, f.key)...); err != nil {
					return err
				}
			}
			changed = append(changed, f.key)
		}
		if len(changed) == 0 {
			return errors.New("nothing to change: give model, description, system or template")
		}
		return nil
	}, "endpoint_update", a.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": a.Name, "changed": changed}, nil
}

func limitSet(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct {
		Scope, Name, Requests string
		Burst                 int64
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if !slices.Contains(limitScopes, a.Scope) || a.Name == "" {
		return nil, fmt.Errorf("scope must be one of %v, and name is required", limitScopes)
	}
	if _, err := config.ParseRate(a.Requests); err != nil {
		return nil, fmt.Errorf("requests: %v", err)
	}
	var value any = a.Requests
	if a.Burst > 0 {
		value = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle, Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "requests"}, {Kind: yaml.ScalarNode, Tag: "!!str", Value: a.Requests},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "burst"}, {Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(a.Burst)}}}
	}
	err := c.editConfig(ctx, who, c.o.ConfigPath, func(d *configedit.Doc) error {
		if n, ok := value.(*yaml.Node); ok {
			return d.SetNode(n, "limits", a.Scope, a.Name)
		}
		return d.Set(value, "limits", a.Scope, a.Name)
	}, "limit_set", "limits."+a.Scope+"."+a.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"scope": a.Scope, "name": a.Name, "requests": a.Requests, "burst": a.Burst}, nil
}

func limitRemove(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct{ Scope, Name string }
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	err := c.editConfig(ctx, who, c.o.ConfigPath, func(d *configedit.Doc) error {
		if !d.Delete("limits", a.Scope, a.Name) {
			return notFound{fmt.Errorf("no limit limits.%s.%s", a.Scope, a.Name)}
		}
		prune(d, "limits", a.Scope)
		return nil
	}, "limit_remove", "limits."+a.Scope+"."+a.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"removed": "limits." + a.Scope + "." + a.Name}, nil
}

func budgetSet(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var raw struct {
		Scope         string   `json:"scope"`
		Name          string   `json:"name"`
		DailyUSD      *float64 `json:"daily_usd"`
		MonthlyUSD    *float64 `json:"monthly_usd"`
		DailyTokens   *int64   `json:"daily_tokens"`
		MonthlyTokens *int64   `json:"monthly_tokens"`
	}
	if err := decode(args, &raw); err != nil {
		return nil, err
	}
	if !slices.Contains(budgetScopes, raw.Scope) || (raw.Scope == "total") != (raw.Name == "") {
		return nil, fmt.Errorf("scope must be one of %v; name is required, except for total", budgetScopes)
	}
	at := []string{"budgets", raw.Scope}
	if raw.Name != "" {
		at = append(at, raw.Name)
	}
	type field struct {
		key       string
		v         any
		set, zero bool
	}
	usd := func(k string, p *float64) field { return field{k, deref(p), p != nil, p != nil && *p == 0} }
	tok := func(k string, p *int64) field { return field{k, deref(p), p != nil, p != nil && *p == 0} }
	fields := []field{usd("daily_usd", raw.DailyUSD), usd("monthly_usd", raw.MonthlyUSD),
		tok("daily_tokens", raw.DailyTokens), tok("monthly_tokens", raw.MonthlyTokens)}
	err := c.editConfig(ctx, who, c.o.ConfigPath, func(d *configedit.Doc) error {
		n := 0
		for _, f := range fields {
			switch {
			case !f.set:
				continue
			case f.zero:
				d.Delete(append(at, f.key)...)
			default:
				if err := d.Set(f.v, append(at, f.key)...); err != nil {
					return err
				}
			}
			n++
		}
		if n == 0 {
			return errors.New("nothing to change: give daily_usd, monthly_usd, daily_tokens or monthly_tokens")
		}
		prune(d, at...)
		return nil
	}, "budget_set", "budgets."+raw.Scope+map[bool]string{true: "." + raw.Name}[raw.Name != ""])
	if err != nil {
		return nil, err
	}
	return map[string]any{"budgets": asYAML(c.o.Snapshot().Config.Budgets)}, nil
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// prune removes the mappings along path that a removal left empty,
// innermost first.
func prune(d *configedit.Doc, path ...string) {
	for i := len(path); i > 0; i-- {
		n := d.Get(path[:i]...)
		if n == nil || n.Kind != yaml.MappingNode || len(n.Content) > 0 {
			return
		}
		d.Delete(path[:i]...)
	}
}
