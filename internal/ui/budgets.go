// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

var budgetCols = []col{{"daily_usd", "Per day $", ""}, {"monthly_usd", "Per month $", ""}, {"daily_tokens", "Tokens per day", ""}, {"monthly_tokens", "Tokens per month", ""}}

// readBudget reads one budget mapping as written.
func readBudget(n *yaml.Node) map[string]string {
	row := map[string]string{}
	if n != nil && n.Kind == yaml.MappingNode {
		for _, kv := range entries2(n) {
			row[kv[0].Value] = kv[1].Value
		}
	}
	return row
}

func (u *UI) budgetsPage(w http.ResponseWriter, r *http.Request, s *session) {
	f, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "budgets", err)
		return
	}
	p := policyForm{Kind: "budgets", Base: f.Hash, Cols: budgetCols, Total: readBudget(d.Get("budgets", "total"))}
	if tz := d.Get("budgets", "timezone"); tz != nil {
		p.Timezone = tz.Value
	}
	p.Tables = u.tables(budgetScopes, func(scope string) []map[string]string {
		var rows []map[string]string
		for _, e := range entries(d, "budgets", scope) {
			row := readBudget(e[1])
			row["name"] = e[0].Value
			rows = append(rows, row)
		}
		return rows
	})
	u.render(w, r, s, http.StatusOK, "policy", page{Title: "Budgets", Active: "budgets", Data: p})
}

// budgetNode builds a budget's flow mapping from the set fields.
func budgetNode(row map[string]string, where string) (*yaml.Node, error) {
	var keys []string
	vals := map[string]*yaml.Node{}
	for _, c := range budgetCols {
		s := strings.TrimPrefix(row[c.Key], "$")
		if s == "" {
			continue
		}
		var v any
		if strings.HasSuffix(c.Key, "_usd") {
			x, err := strconv.ParseFloat(s, 64)
			if err != nil || x <= 0 {
				return nil, fmt.Errorf("%s.%s: %q is not an amount above 0", where, c.Key, row[c.Key])
			}
			v = x
		} else {
			x, err := strconv.ParseInt(strings.ReplaceAll(s, ",", ""), 10, 64)
			if err != nil || x <= 0 {
				return nil, fmt.Errorf("%s.%s: %q is not a whole number above 0", where, c.Key, row[c.Key])
			}
			v = x
		}
		n, err := configedit.Node(v)
		if err != nil {
			return nil, err
		}
		keys, vals[c.Key] = append(keys, c.Key), n
	}
	m := mappingOf(keys, vals)
	m.Style = yaml.FlowStyle
	return m, nil
}

func (u *UI) budgetsSave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	posted := postedRows(r.PostForm, budgetCols)
	p := policyForm{Kind: "budgets", Base: r.PostFormValue("base"), Cols: budgetCols,
		Timezone: strings.TrimSpace(r.PostFormValue("timezone")), Total: map[string]string{}}
	for _, c := range budgetCols {
		p.Total[c.Key] = strings.TrimSpace(r.PostFormValue("total_" + c.Key))
	}
	p.Tables = u.tables(budgetScopes, func(scope string) []map[string]string { return posted[scope] })
	show := func(status int, msg string, diff []textdiff.Line, removed, added int, valid bool) {
		p.Error, p.Diff, p.Removed, p.Added, p.Valid = msg, diff, removed, added, valid
		u.render(w, r, s, status, "policy", page{Title: "Budgets", Active: "budgets", Data: p})
	}
	change := func(d *configedit.Doc) error {
		if p.Timezone != "" {
			if _, err := time.LoadLocation(p.Timezone); err != nil {
				return fmt.Errorf("budgets.timezone: %q is not a time zone (e.g. Europe/Berlin)", p.Timezone)
			}
			if err := d.Set(p.Timezone, "budgets", "timezone"); err != nil {
				return err
			}
		} else {
			d.Delete("budgets", "timezone")
		}
		total, err := budgetNode(p.Total, "budgets.total")
		if err != nil {
			return err
		}
		if len(total.Content) == 0 {
			d.Delete("budgets", "total")
		} else if err := d.Merge(total, "budgets", "total"); err != nil {
			return err
		}
		out := map[string]*yaml.Node{}
		for scope, rows := range posted {
			var keys []string
			vals := map[string]*yaml.Node{}
			for _, row := range rows {
				name := row["name"]
				if name == "" {
					return fmt.Errorf("budgets.%s: an entry has no name (use * for every one)", scope)
				}
				if _, dup := vals[name]; dup {
					return fmt.Errorf("budgets.%s.%s is listed twice", scope, name)
				}
				n, err := budgetNode(row, "budgets."+scope+"."+name)
				if err != nil {
					return err
				}
				if len(n.Content) == 0 {
					return fmt.Errorf("budgets.%s.%s sets no limit", scope, name)
				}
				keys, vals[name] = append(keys, name), n
			}
			out[scope] = mappingOf(keys, vals)
		}
		return setScopes(d, "budgets", budgetScopes, out)
	}
	if u.editConfig(w, r, s, p.Base, change, "budgets_save", "budgets", show) {
		u.redirect(w, r, "/policies/budgets?done=policy")
	}
}
