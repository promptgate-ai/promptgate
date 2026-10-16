// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

type statJSON struct {
	Group    string  `json:"group,omitempty"`
	Requests int64   `json:"requests"`
	Errors   int64   `json:"errors"`
	P50Ms    float64 `json:"p50_ms"`
	P95Ms    float64 `json:"p95_ms"`
	TTFB50Ms float64 `json:"ttfb_p50_ms"`
	Input    int64   `json:"input_tokens"`
	Output   int64   `json:"output_tokens"`
	CostUSD  float64 `json:"cost_usd"`
	Unpriced int64   `json:"unpriced_requests"`
}

func newStatsCommand(app *App) *cobra.Command {
	var (
		since  time.Duration
		by     string
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Summarise requests, latency, tokens and cost",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := app.openLog()
			if err != nil {
				return err
			}
			defer r.Close()
			stats, err := r.Stats(cmd.Context(), time.Now().Add(-since), by)
			if err != nil {
				return err
			}
			if asJSON {
				out := make([]statJSON, 0, len(stats))
				for _, s := range stats {
					out = append(out, statJSON{s.Group, s.Requests, s.Errors, ms(s.P50), ms(s.P95), ms(s.TTFB50),
						s.Input, s.Output, s.Cost, s.Unpriced})
				}
				return json.NewEncoder(app.Out).Encode(out)
			}
			if len(stats) == 0 {
				_, err := fmt.Fprintf(app.Out, "No requests in the last %s.\n", since)
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', tabwriter.AlignRight)
			header := "REQUESTS\tERRORS\tP50\tP95\tTTFB P50\tTOKENS IN\tTOKENS OUT\tCOST\t"
			if by != "" {
				header = "\t" + header
			}
			fmt.Fprintln(w, header)
			for _, s := range stats {
				if by != "" {
					group := s.Group
					if group == "" {
						group = "(none)"
					}
					fmt.Fprintf(w, "%s\t", group)
				}
				cost := fmt.Sprintf("$%.4f", s.Cost)
				if s.Unpriced > 0 {
					cost += fmt.Sprintf(" (+%d unpriced)", s.Unpriced)
				}
				fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%s\t%d\t%d\t%s\t\n", s.Requests, s.Errors,
					fmtDur(s.P50), fmtDur(s.P95), fmtDur(s.TTFB50), s.Input, s.Output, cost)
			}
			return w.Flush()
		},
	}
	fl := cmd.Flags()
	fl.DurationVar(&since, "since", 24*time.Hour, "time window, e.g. 1h or 168h")
	fl.StringVar(&by, "by", "", "group by provider, model or key")
	fl.BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}
