// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"cmp"
	"slices"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// userBudgetLines lists end users against budgets.users: users with
// spend this month under their own entry or "*", plus named entries
// nobody has used yet. Users are named key/user and ordered by how much
// of a limit they have used; top > 0 keeps that many users.
func userBudgetLines(cfg *config.Config, spend map[[2]string]store.Spend, top int) []budgetLine {
	bs := cfg.Budgets.Users
	if len(bs) == 0 {
		return nil
	}
	// Spend is keyed by the id as logged; named entries by the id sent.
	named := map[string]string{} // logged → sent
	for n := range bs {
		if n != config.AnyLimit {
			named[loggedUser(cfg, n)] = n
		}
	}
	type user struct {
		name  string
		lines []budgetLine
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
	var out []budgetLine
	for _, u := range users {
		out = append(out, u.lines...)
	}
	return out
}
