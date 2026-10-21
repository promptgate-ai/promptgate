// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/http"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

var limitCols = []col{{"requests", "Requests", "60/m"}, {"burst", "Burst", "default: the rate's N"}}

// fileDoc opens the config file as written.
func (u *UI) fileDoc() (*configedit.File, *configedit.Doc, error) {
	f, err := configedit.Read(u.opts.ConfigPath)
	if err != nil {
		return nil, nil, err
	}
	d, err := configedit.Parse(f.Raw)
	return f, d, err
}

// entries walks the mapping at path in file order.
func entries(d *configedit.Doc, path ...string) [][2]*yaml.Node {
	n := d.Get(path...)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	var out [][2]*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, [2]*yaml.Node{n.Content[i], n.Content[i+1]})
	}
	return out
}

func (u *UI) limitsPage(w http.ResponseWriter, r *http.Request, s *session) {
	f, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "limits", err)
		return
	}
	p := policyForm{Kind: "limits", Base: f.Hash, Cols: limitCols}
	p.Tables = u.tables(limitScopes, func(scope string) []map[string]string {
		var rows []map[string]string
		for _, e := range entries(d, "limits", scope) {
			row := map[string]string{"name": e[0].Value, "requests": e[1].Value}
			if e[1].Kind == yaml.MappingNode {
				for _, kv := range entries2(e[1]) {
					row[kv[0].Value] = kv[1].Value
				}
			}
			rows = append(rows, row)
		}
		return rows
	})
	u.render(w, r, s, http.StatusOK, "policy", page{Title: "Rate limits", Active: "limits", Data: p})
}

func entries2(n *yaml.Node) [][2]*yaml.Node {
	var out [][2]*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, [2]*yaml.Node{n.Content[i], n.Content[i+1]})
	}
	return out
}

func (u *UI) limitsSave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	posted := postedRows(r.PostForm, limitCols)
	p := policyForm{Kind: "limits", Base: r.PostFormValue("base"), Cols: limitCols}
	p.Tables = u.tables(limitScopes, func(scope string) []map[string]string { return posted[scope] })
	show := func(status int, msg string, diff []textdiff.Line, removed, added int, valid bool) {
		p.Error, p.Diff, p.Removed, p.Added, p.Valid = msg, diff, removed, added, valid
		u.render(w, r, s, status, "policy", page{Title: "Rate limits", Active: "limits", Data: p})
	}
	change := func(d *configedit.Doc) error {
		out := map[string]*yaml.Node{}
		for scope, rows := range posted {
			var keys []string
			vals := map[string]*yaml.Node{}
			for _, row := range rows {
				name := row["name"]
				if name == "" {
					return fmt.Errorf("limits.%s: an entry has no name (use * for every one)", scope)
				}
				if _, dup := vals[name]; dup {
					return fmt.Errorf("limits.%s.%s is listed twice", scope, name)
				}
				if _, err := config.ParseRate(row["requests"]); err != nil {
					return fmt.Errorf("limits.%s.%s: %w", scope, name, err)
				}
				n, err := configedit.Node(row["requests"])
				if err != nil {
					return err
				}
				if row["burst"] != "" {
					b, err := strconv.ParseInt(row["burst"], 10, 64)
					if err != nil || b < 1 {
						return fmt.Errorf("limits.%s.%s: burst must be a whole number above 0", scope, name)
					}
					burst, _ := configedit.Node(b)
					n = mappingOf([]string{"requests", "burst"}, map[string]*yaml.Node{"requests": n, "burst": burst})
					n.Style = yaml.FlowStyle
				}
				keys, vals[name] = append(keys, name), n
			}
			out[scope] = mappingOf(keys, vals)
		}
		return setScopes(d, "limits", limitScopes, out)
	}
	if u.editConfig(w, r, s, p.Base, change, "limits_save", "limits", show) {
		u.redirect(w, r, "/policies/limits?done=policy")
	}
}
