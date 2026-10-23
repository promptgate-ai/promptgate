// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/ops"
)

func newEventsCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "events",
		Short: "List the operational events PromptGate publishes",
		Long: "events lists the event types webhooks can subscribe to and metrics count\n" +
			"(promptgate_events_total). Filters take a type, a prefix such as budget.* or *.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			all := ops.Catalogue()
			if asJSON {
				type row struct {
					Type  string `json:"type"`
					Group string `json:"group"`
					Doc   string `json:"description"`
				}
				out := make([]row, 0, len(all))
				for _, k := range all {
					out = append(out, row(k))
				}
				enc := json.NewEncoder(app.Out)
				enc.SetIndent("", "  ")
				return enc.Encode(out)
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "EVENT\tGROUP\tWHEN")
			for _, k := range all {
				fmt.Fprintf(w, "%s\t%s\t%s\n", k.Type, k.Group, k.Doc)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}
