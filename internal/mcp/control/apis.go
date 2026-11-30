// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func init() {
	register(tool{name: "apis", desc: "The API Gateway's APIs: base URL, methods, OAuth connection, header policy names — never header values.",
		schema: `{"type":"object","properties":{}}`, run: apisView})
	register(tool{name: "oauth_connections", desc: "The OAuth connections: connected, expiry, needing a reconnect — never tokens.",
		schema: `{"type":"object","properties":{}}`, run: oauthView})
	strs := `{"type":"array","items":{"type":"string"}}`
	register(tool{name: "api_set", write: true,
		desc: "Create an API Gateway API or change one; fields left out stay. Credentials (headers.set, oauth) and " +
			"private: true are set by people only, and an API carrying credentials keeps its url.",
		schema: `{"type":"object","required":["name"],"properties":{"name":{"type":"string"},` +
			`"url":{"type":"string","description":"absolute http(s) base URL"},"methods":` + strs + `,` +
			`"forward":` + strs + `,"block":` + strs + `,"timeout":{"type":"string","description":"e.g. 30s"},` +
			`"retries":{"type":"integer","minimum":0,"maximum":5},"query":{"type":"string","enum":["keep","drop"]},` +
			`"forwarded":{"type":"boolean"},"disabled":{"type":"boolean"}}}`,
		run: apiSet})
	register(tool{name: "api_delete", write: true, desc: "Remove an API Gateway API.",
		schema: `{"type":"object","required":["name"],"properties":{"name":{"type":"string"}}}`, run: apiDelete})
}

func apisView(_ context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return nil, err
	}
	cfg := c.o.Snapshot().Config
	type row struct {
		Name     string   `json:"name"`
		URL      string   `json:"url"`
		Methods  []string `json:"methods,omitzero"`
		OAuth    string   `json:"oauth,omitzero"`
		Forward  []string `json:"forward,omitzero"`
		Block    []string `json:"block,omitzero"`
		Sets     []string `json:"sets_headers,omitzero"` // names only
		Private  bool     `json:"private,omitzero"`
		Disabled bool     `json:"disabled,omitzero"`
	}
	out := []row{}
	for _, n := range slices.Sorted(maps.Keys(cfg.APIs)) {
		a := cfg.APIs[n]
		out = append(out, row{n, safeURL(a.URL), a.Methods, a.OAuth, a.Headers.Forward, a.Headers.Block,
			slices.Sorted(maps.Keys(a.Headers.Set)), a.Private, a.Disabled})
	}
	return map[string]any{"mount": cfg.Surfaces.APIGateway.Mount, "apis": out}, nil
}

func oauthView(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return nil, err
	}
	if c.o.LogPath == "" {
		return nil, errors.New("OAuth tokens live in the request log, and logging.store is off")
	}
	st, err := store.OpenOAuth(c.o.LogPath)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	sts, err := oauth.Statuses(ctx, c.o.Snapshot().Config, st)
	if err != nil {
		return nil, err
	}
	return map[string]any{"connections": sts}, nil
}

func apiSet(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct {
		Name, URL, Timeout, Query string
		Methods, Forward, Block   []string
		Retries                   *int
		Forwarded, Disabled       *bool
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if a.Name == "" {
		return nil, errors.New("name is required")
	}
	cur, exists := c.o.Snapshot().Config.APIs[a.Name]
	switch {
	case !exists && a.URL == "":
		return nil, fmt.Errorf("API %q doesn't exist yet: url is required", a.Name)
	case exists && a.URL != "" && a.URL != cur.URL && (cur.OAuth != "" || len(cur.Headers.Set) > 0 || cur.Private):
		// Pointing an API that carries credentials (or reaches the
		// internal network) elsewhere would hand them to another host.
		return nil, fmt.Errorf("API %q carries credentials or is private: its url is changed by people (YAML or web UI) only", a.Name)
	}
	var changed []string
	err := c.editConfig(ctx, who, c.o.ConfigPath, func(d *configedit.Doc) error {
		at := []string{"apis", a.Name}
		set := func(key string, v any, nested ...string) error {
			changed = append(changed, key)
			return d.Set(v, append(append(slices.Clone(at), nested...), key)...)
		}
		for _, f := range []struct {
			key string
			v   any
			ok  bool
		}{{"url", a.URL, a.URL != ""}, {"methods", a.Methods, a.Methods != nil}, {"timeout", a.Timeout, a.Timeout != ""},
			{"query", a.Query, a.Query != ""}, {"retries", value(a.Retries), a.Retries != nil},
			{"forwarded", value(a.Forwarded), a.Forwarded != nil}, {"disabled", value(a.Disabled), a.Disabled != nil}} {
			if f.ok {
				if err := set(f.key, f.v); err != nil {
					return err
				}
			}
		}
		for _, f := range []struct {
			key string
			v   []string
		}{{"forward", a.Forward}, {"block", a.Block}} {
			if f.v != nil {
				if err := set(f.key, f.v, "headers"); err != nil {
					return err
				}
			}
		}
		if len(changed) == 0 {
			return errors.New("nothing to change")
		}
		return nil
	}, "api_set", a.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": a.Name, "created": !exists, "changed": changed}, nil
}

func apiDelete(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct{ Name string }
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if _, ok := c.o.Snapshot().Config.APIs[a.Name]; !ok {
		return nil, notFound{fmt.Errorf("no API named %q", a.Name)}
	}
	err := c.editConfig(ctx, who, c.o.ConfigPath, func(d *configedit.Doc) error {
		d.Delete("apis", a.Name)
		return nil
	}, "api_delete", a.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": a.Name, "deleted": true}, nil
}

// value is a pointer's value, or nil.
func value[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
