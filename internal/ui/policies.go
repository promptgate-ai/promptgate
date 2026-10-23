// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// scope is one section of limits or budgets, in the config's naming.
type scope struct{ Key, Label, Hint string }

// budgetScopes are where budgets apply; limits apply there too and to
// MCP servers and tools.
var budgetScopes = []scope{
	{"keys", "Keys", "per pg_ key"},
	{"models", "Model aliases", "per alias"},
	{"providers", "Providers", "per provider"},
	{"endpoints", "Endpoints", "per AI Gateway endpoint"},
	{"users", "End users", "per key and end user"},
}

var limitScopes = append(slices.Clone(budgetScopes),
	scope{"mcp", "MCP servers and tools", "per MCP server or server/tool, shared by all keys"},
	scope{"apis", "API Gateway APIs", "per API, shared by all keys"})

// col is one value column of a scope table.
type col struct{ Key, Label, Placeholder string }

// scopeTable is one scope's entries; Names are suggestions.
type scopeTable struct {
	Key, Label, Hint string
	Names            []string
	Rows             []map[string]string
}

// policyForm is the data of the limits and budgets pages.
type policyForm struct {
	Kind, Base, Error string
	Cols              []col
	Tables            []scopeTable
	Timezone          string
	Total             map[string]string
	Valid             bool
	Diff              []textdiff.Line
	Removed, Added    int
}

// scopeNames suggests the configured names of each scope.
func (u *UI) scopeNames() map[string][]string {
	snap := u.opts.Snapshot()
	out := map[string][]string{}
	for _, k := range snap.Config.Keys {
		out["keys"] = append(out["keys"], k.Name)
	}
	for n := range snap.Aliases {
		out["models"] = append(out["models"], n)
	}
	for _, p := range snap.Providers.All() {
		out["providers"] = append(out["providers"], p.Name)
	}
	for _, e := range snap.Endpoints.All() {
		out["endpoints"] = append(out["endpoints"], e.Slug)
	}
	for n := range snap.Config.MCP.Servers {
		out["mcp"] = append(out["mcp"], n)
	}
	for n := range snap.Config.APIs {
		out["apis"] = append(out["apis"], n)
	}
	for k, v := range out {
		slices.Sort(v)
		out[k] = append([]string{"*"}, v...)
	}
	out["users"] = []string{"*"}
	return out
}

// tables builds the scope tables from rows read per scope.
func (u *UI) tables(list []scope, rows func(scope string) []map[string]string) []scopeTable {
	names := u.scopeNames()
	out := make([]scopeTable, 0, len(list))
	for _, s := range list {
		out = append(out, scopeTable{Key: s.Key, Label: s.Label, Hint: s.Hint, Names: names[s.Key], Rows: rows(s.Key)})
	}
	return out
}

// postedRows reads the rows of every scope table: parallel lists named
// row_scope, row_name and row_<column>.
func postedRows(v url.Values, cols []col) map[string][]map[string]string {
	out := map[string][]map[string]string{}
	for i, scope := range v["row_scope"] {
		row := map[string]string{"name": formCell(v, "row_name", i)}
		empty := true
		for _, c := range cols {
			row[c.Key] = formCell(v, "row_"+c.Key, i)
			empty = empty && row[c.Key] == ""
		}
		if row["name"] == "" && empty {
			continue // a row left blank
		}
		out[scope] = append(out[scope], row)
	}
	return out
}

func formCell(v url.Values, k string, i int) string {
	if vals := v[k]; i < len(vals) {
		return strings.TrimSpace(vals[i])
	}
	return ""
}

// editConfig changes the config file — the preview shows the diff and
// what validation says, a save writes it through the checked path. It
// renders f's page itself on errors and previews and reports whether it
// saved.
func (u *UI) editConfig(w http.ResponseWriter, r *http.Request, s *session, base string, change func(*configedit.Doc) error,
	action, detail string, show func(status int, msg string, diff []textdiff.Line, removed, added int, valid bool)) bool {
	cur, err := configedit.Read(u.opts.ConfigPath)
	if err != nil {
		u.fail(w, "config read", err)
		return false
	}
	d, err := configedit.Parse(cur.Raw)
	if err == nil {
		err = change(d)
	}
	if err != nil {
		show(http.StatusUnprocessableEntity, err.Error(), nil, 0, 0, false)
		return false
	}
	raw, err := d.Bytes()
	if err != nil {
		u.fail(w, "config render", err)
		return false
	}
	all := textdiff.Lines(configedit.Lines(cur.Raw), configedit.Lines(raw))
	removed, added := textdiff.Count(all)
	diff := textdiff.Hunks(all, 3)
	if r.PostFormValue("action") != "save" {
		if err := u.checkFile(u.opts.ConfigPath, raw); err != nil {
			show(http.StatusUnprocessableEntity, err.Error(), diff, removed, added, false)
			return false
		}
		show(http.StatusOK, "", diff, removed, added, true)
		return false
	}
	if msg, status := u.saveFile(r, s, u.opts.ConfigPath, base, raw, action, detail); msg != "" {
		show(status, msg, diff, removed, added, false)
		return false
	}
	return true
}

// setScopes writes each scope's entries under section (limits or
// budgets): a scope without entries is removed, an unchanged entry keeps
// its layout and comments, and an empty section goes too.
func setScopes(d *configedit.Doc, section string, list []scope, entries map[string]*yaml.Node) error {
	for _, s := range list {
		m, ok := entries[s.Key]
		if !ok || len(m.Content) == 0 {
			d.Delete(section, s.Key)
			continue
		}
		if err := d.Merge(m, section, s.Key); err != nil {
			return err
		}
	}
	if n := d.Get(section); n != nil && n.Kind == yaml.MappingNode && len(n.Content) == 0 {
		d.Delete(section)
	}
	return nil
}

// mappingOf builds a YAML mapping from ordered keys and values.
func mappingOf(keys []string, vals map[string]*yaml.Node) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, k := range keys {
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, vals[k])
	}
	return m
}
