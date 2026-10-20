// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"cmp"
	"slices"
	"sort"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/identity"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Line is one limit of one budget with what has been used of it.
type Line struct {
	Scope string  `json:"scope"` // total, key, provider, user
	Name  string  `json:"name,omitempty"`
	Field string  `json:"field"` // daily_usd, …
	Used  float64 `json:"used"`
	Limit float64 `json:"limit"`
}

// Lines expands the configured budgets: "*" entries list every
// configured key and endpoint, and every provider that has traffic,
// without its own.
func Lines(cfg *config.Config, sp store.Spending) []Line {
	keys, providers := sp.Keys, sp.Providers
	var out []Line
	add := func(scope, name string, b config.Budget, s store.Spend) { addLines(&out, scope, name, b, s) }
	var total store.Spend
	for _, s := range providers {
		total.DayUSD, total.MonthUSD = total.DayUSD+s.DayUSD, total.MonthUSD+s.MonthUSD
		total.DayTokens, total.MonthTokens = total.DayTokens+s.DayTokens, total.MonthTokens+s.MonthTokens
	}
	add("total", "", cfg.Budgets.Total, total)
	keyNames := make([]string, 0, len(cfg.Keys))
	for _, k := range cfg.Keys {
		keyNames = append(keyNames, k.Name)
	}
	expand(cfg.Budgets.Keys, keyNames, keys, func(n string, b config.Budget, s store.Spend) { add("key", n, b, s) })
	provNames := make([]string, 0, len(providers))
	for n := range providers {
		provNames = append(provNames, n)
	}
	expand(cfg.Budgets.Providers, provNames, providers, func(n string, b config.Budget, s store.Spend) { add("provider", n, b, s) })
	epNames := make([]string, 0, len(cfg.Endpoints))
	for n := range cfg.Endpoints {
		epNames = append(epNames, n)
	}
	expand(cfg.Budgets.Endpoints, epNames, sp.Endpoints, func(n string, b config.Budget, s store.Spend) { add("endpoint", n, b, s) })
	return out
}

// addLines appends a line per limit b sets.
func addLines(out *[]Line, scope, name string, b config.Budget, s store.Spend) {
	for _, f := range []struct {
		field       string
		limit, used float64
	}{
		{"daily_usd", b.DailyUSD, s.DayUSD},
		{"monthly_usd", b.MonthlyUSD, s.MonthUSD},
		{"daily_tokens", float64(b.DailyTokens), float64(s.DayTokens)},
		{"monthly_tokens", float64(b.MonthlyTokens), float64(s.MonthTokens)},
	} {
		if f.limit > 0 {
			*out = append(*out, Line{scope, name, f.field, f.used, f.limit})
		}
	}
}

// expand calls fn for each named budget and, for "*", for each of names
// without an entry of its own, sorted by name.
func expand(budgets map[string]config.Budget, names []string, spend map[string]store.Spend, fn func(string, config.Budget, store.Spend)) {
	set := map[string]config.Budget{}
	for n, b := range budgets {
		if n != config.AnyLimit {
			set[n] = b
		}
	}
	if wildcard, ok := budgets[config.AnyLimit]; ok {
		for _, n := range names {
			if _, own := set[n]; !own && n != "" {
				set[n] = wildcard
			}
		}
	}
	sorted := make([]string, 0, len(set))
	for n := range set {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		fn(n, set[n], spend[n])
	}
}

// UserLines lists end users against budgets.users: users with
// spend this month under their own entry or "*", plus named entries
// nobody has used yet. Users are named key/user and ordered by how much
// of a limit they have used; top > 0 keeps that many users.
func UserLines(cfg *config.Config, spend map[[2]string]store.Spend, top int) []Line {
	bs := cfg.Budgets.Users
	if len(bs) == 0 {
		return nil
	}
	// Spend is keyed by the id as logged; named entries by the id sent.
	logged := identity.New(cfg.Users)
	named := map[string]string{} // logged → sent
	for n := range bs {
		if n != config.AnyLimit {
			named[logged.Logged(identity.User{ID: n})] = n
		}
	}
	type user struct {
		name  string
		lines []Line
		share float64
	}
	var users []user
	seen := map[string]bool{}
	collect := func(name string, b config.Budget, s store.Spend) {
		var u user
		addLines(&u.lines, "user", name, b, s)
		for _, l := range u.lines {
			u.share = max(u.share, l.Used/l.Limit)
		}
		u.name = name
		users = append(users, u)
	}
	for ku, s := range spend {
		key, id := ku[0], ku[1]
		b, ok := bs[config.AnyLimit]
		if sent, own := named[id]; own {
			b, ok, id = bs[sent], true, sent
			seen[sent] = true
		}
		if ok {
			collect(key+"/"+id, b, s)
		}
	}
	for n, b := range bs {
		if n != config.AnyLimit && !seen[n] {
			collect(n, b, store.Spend{})
		}
	}
	slices.SortFunc(users, func(a, b user) int {
		return cmp.Or(cmp.Compare(b.share, a.share), cmp.Compare(a.name, b.name))
	})
	if top > 0 && len(users) > top {
		users = users[:top]
	}
	var out []Line
	for _, u := range users {
		out = append(out, u.lines...)
	}
	return out
}
