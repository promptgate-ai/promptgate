// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// budgetLine is one limit of one budget with what has been used of it.
type budgetLine struct {
	Scope string  `json:"scope"` // total, key, provider, user
	Name  string  `json:"name,omitempty"`
	Field string  `json:"field"` // daily_usd, …
	Used  float64 `json:"used"`
	Limit float64 `json:"limit"`
}

func newBudgetsCommand(app *App) *cobra.Command {
	var (
		asJSON bool
		top    int
	)
	cmd := &cobra.Command{
		Use:   "budgets",
		Short: "Show spend against the configured budgets",
		Long: "Show what each budget has used of its daily and monthly limits, read from\n" +
			"the request log. A running gateway may be a few hundred milliseconds ahead.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			b := l.cfg.Budgets
			if b.IsZero() {
				_, err := fmt.Fprintln(app.Out, "No budgets configured. Add a budgets: section to the config.")
				return err
			}
			path, err := app.logPath(l.cfg)
			if err != nil {
				return err
			}
			if path == "" {
				return errors.New("the request log is disabled (logging.store: off)")
			}
			r, err := store.OpenReader(path)
			if err != nil {
				return err
			}
			defer r.Close()
			loc, _ := b.Location() // validated on load
			y, m, d := time.Now().In(loc).Date()
			sp, err := r.Spending(cmd.Context(), time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, 1, 0, 0, 0, 0, loc))
			if err != nil {
				return err
			}
			lines := budgetLines(l.cfg, sp)
			if len(b.Users) > 0 {
				users, err := r.UserSpending(cmd.Context(), time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, 1, 0, 0, 0, 0, loc), loc)
				if err != nil {
					return err
				}
				lines = append(lines, userBudgetLines(l.cfg, users, top)...)
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(lines)
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "SCOPE\tNAME\tLIMIT\tUSED\tOF\t")
			for _, x := range lines {
				pct := ""
				if x.Limit > 0 {
					pct = fmt.Sprintf(" (%.0f%%)", 100*x.Used/x.Limit)
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s%s\t%s\t\n", x.Scope, x.Name, x.Field, amount(x.Field, x.Used), pct, amount(x.Field, x.Limit))
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	cmd.Flags().IntVar(&top, "top", 10, "end users to show, most used first (0: all)")
	return cmd
}

// budgetLines expands the configured budgets: "*" entries list every
// configured key and endpoint, and every provider that has traffic,
// without its own.
func budgetLines(cfg *config.Config, sp store.Spending) []budgetLine {
	keys, providers := sp.Keys, sp.Providers
	var out []budgetLine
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
func addLines(out *[]budgetLine, scope, name string, b config.Budget, s store.Spend) {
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
			*out = append(*out, budgetLine{scope, name, f.field, f.used, f.limit})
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

func amount(field string, v float64) string {
	if field == "daily_usd" || field == "monthly_usd" {
		return fmt.Sprintf("$%.2f", v)
	}
	return fmt.Sprintf("%.0f", v)
}
