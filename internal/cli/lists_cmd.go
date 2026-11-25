// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/lists"
)

// listRow is one lists entry of the config with what is known about it.
type listRow struct {
	Scope   string    `json:"scope"`
	Guard   string    `json:"guard"`
	Source  string    `json:"source"` // file, or URL without query
	Into    string    `json:"into,omitempty"`
	Entries int       `json:"entries"`
	Updated time.Time `json:"updated,omitzero"` // file modified / list last changed
	Checked time.Time `json:"checked,omitzero"` // URL: last successful request
	Status  string    `json:"status"`           // ok, not fetched yet, or the error
}

func newListsCommand(app *App) *cobra.Command {
	var asJSON, check bool
	cmd := &cobra.Command{
		Use:   "lists",
		Short: "Show the guardrail lists: files and URLs, entries, last update",
		Long: "Guardrails read entries from files and URLs with lists: (see the guardrails\n" +
			"docs). A running gateway fetches URLs in the background and keeps the last good\n" +
			"copy; this shows what it has. --check fetches every URL now without storing it,\n" +
			"to try a new URL or token before the gateway uses it.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			rows := app.listRows(l.cfg)
			if check {
				f := &lists.Fetcher{}
				for i := range rows {
					if rows[i].src.URL == "" {
						continue
					}
					n, err := f.Try(cmd.Context(), rows[i].src)
					rows[i].Entries, rows[i].Status = n, "ok (fetched now)"
					if err != nil {
						rows[i].Entries, rows[i].Status = 0, err.Error()
					}
				}
			}
			if asJSON {
				out := make([]listRow, len(rows))
				for i, r := range rows {
					out[i] = r.listRow
				}
				return json.NewEncoder(app.Out).Encode(out)
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintln(app.Out, "No guardrail reads a list (lists: in the guardrails docs).")
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "SCOPE\tGUARD\tSOURCE\tINTO\tENTRIES\tUPDATED\tSTATUS")
			for _, r := range rows {
				updated := "-"
				if !r.Updated.IsZero() {
					updated = r.Updated.Local().Format("2006-01-02 15:04")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", r.Scope, r.Guard, r.Source, r.Into, r.Entries, updated, r.Status)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	cmd.Flags().BoolVar(&check, "check", false, "fetch every URL now (nothing is stored)")
	return cmd
}

type sourceRow struct {
	listRow
	src lists.Source
}

// listRows describes every lists entry of the config, in config order.
func (a *App) listRows(cfg *config.Config) []sourceRow {
	store := a.listStore()
	var rows []sourceRow
	cfg.Guardrails.EachRules(func(scope string, rules config.GuardRules) {
		for _, guard := range slices.Sorted(maps.Keys(rules)) {
			items, _ := rules[guard]["lists"].([]any)
			for _, item := range items {
				r := sourceRow{listRow: listRow{Scope: scope, Guard: guard}}
				src, err := lists.Decode(item)
				if err != nil {
					r.Source, r.Status = "?", err.Error()
					rows = append(rows, r)
					continue
				}
				r.src, r.Source, r.Into = src, src.Name(), src.Into
				a.describeList(store, &r)
				rows = append(rows, r)
			}
		}
	})
	return rows
}

func (a *App) describeList(store lists.Local, r *sourceRow) {
	entries, err := store.Entries(r.src)
	r.Entries, r.Status = len(entries), "ok"
	if err != nil {
		r.Status = err.Error()
	}
	if r.src.File != "" {
		if info, err := os.Stat(r.src.File); err == nil {
			r.Updated = info.ModTime()
		}
		return
	}
	m, ok := store.Status(r.src)
	switch {
	case !ok && err == nil:
		r.Status = "not fetched yet"
	case ok && m.Checked.IsZero() && m.Error != "": // never fetched
		r.Status = "not fetched yet: " + m.Error
	case ok:
		r.Updated, r.Checked = m.Fetched, m.Checked
		if m.Error != "" {
			r.Status = fmt.Sprintf("failing since %s: %s (the last copy is used)", m.Failed.Local().Format("2006-01-02 15:04"), m.Error)
		}
	}
}
