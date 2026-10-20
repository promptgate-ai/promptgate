// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/store"
)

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
			lines, err := budget.Status(cmd.Context(), r, l.cfg, time.Now(), top)
			if err != nil {
				return err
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

func amount(field string, v float64) string {
	if field == "daily_usd" || field == "monthly_usd" {
		return fmt.Sprintf("$%.2f", v)
	}
	return fmt.Sprintf("%.0f", v)
}
