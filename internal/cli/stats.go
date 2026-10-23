// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/store"
)

type statJSON struct {
	Group    string  `json:"group,omitempty"`
	Key      string  `json:"key,omitempty"`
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
		since   time.Duration
		by      string
		key     string
		surface string
		top     int
		asJSON  bool
	)
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Summarise requests, latency, tokens and cost",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if key != "" && by != "user" {
				return errors.New("--key works with --by user")
			}
			switch by {
			case "server", "tool":
				surface = "mcp"
			case "api", "method":
				surface = "api"
			}
			if surface != "ai" && surface != "mcp" && surface != "api" {
				return fmt.Errorf("--surface is ai, mcp or api, not %q", surface)
			}
			r, cfg, err := app.openLog()
			if err != nil {
				return err
			}
			defer r.Close()
			var stats []store.Stat
			if surface != "ai" {
				what, read := "MCP", r.MCPStats
				if surface == "api" {
					what, read = "API Gateway", r.APIStats
				}
				if stats, err = read(cmd.Context(), time.Now().Add(-since), by); err != nil {
					return err
				}
				if top > 0 && len(stats) > top {
					stats = stats[:top]
				}
				return printSurfaceStats(app.Out, stats, what, by, since, asJSON)
			}
			if by == "user" {
				loc, _ := cfg.Budgets.Location() // validated on load
				stats, err = r.UserStats(cmd.Context(), time.Now().Add(-since), loc, key, top)
			} else if stats, err = r.Stats(cmd.Context(), time.Now().Add(-since), by); top > 0 && len(stats) > top {
				stats = stats[:top]
			}
			if err != nil {
				return err
			}
			if asJSON {
				out := make([]statJSON, 0, len(stats))
				for _, s := range stats {
					out = append(out, statJSON{s.Group, s.Key, s.Requests, s.Errors, ms(s.P50), ms(s.P95), ms(s.TTFB50),
						s.Input, s.Output, s.Cost, s.Unpriced})
				}
				return json.NewEncoder(app.Out).Encode(out)
			}
			if len(stats) == 0 {
				_, err := fmt.Fprintf(app.Out, "No requests in the last %s.\n", since)
				return err
			}
			if by == "user" {
				return printUserStats(app.Out, stats)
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
				fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%s\t%d\t%d\t%s\t\n", s.Requests, s.Errors,
					fmtDur(s.P50), fmtDur(s.P95), fmtDur(s.TTFB50), s.Input, s.Output, fmtCost(s))
			}
			return w.Flush()
		},
	}
	fl := cmd.Flags()
	fl.DurationVar(&since, "since", 24*time.Hour, "time window, e.g. 1h or 168h")
	fl.StringVar(&by, "by", "", "group by provider, model, key, endpoint or user (whole days, biggest spenders first); MCP: server, tool or key; API Gateway: api, method or key")
	fl.StringVar(&surface, "surface", "ai", "ai: model requests; mcp: MCP gateway requests (implied by --by server|tool); api: API Gateway requests (implied by --by api|method)")
	fl.StringVar(&key, "key", "", "with --by user: only this pg_ key's users")
	fl.IntVar(&top, "top", 0, "show only the first n groups")
	fl.BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

// printSurfaceStats lists MCP or API Gateway requests: no tokens, no
// cost, and the time to the first byte isn't shown for them.
func printSurfaceStats(out io.Writer, stats []store.Stat, what, by string, since time.Duration, asJSON bool) error {
	if asJSON {
		type row struct {
			Group    string  `json:"group,omitempty"`
			Requests int64   `json:"requests"`
			Errors   int64   `json:"errors"`
			P50Ms    float64 `json:"p50_ms"`
			P95Ms    float64 `json:"p95_ms"`
		}
		rows := make([]row, 0, len(stats))
		for _, s := range stats {
			rows = append(rows, row{s.Group, s.Requests, s.Errors, ms(s.P50), ms(s.P95)})
		}
		return json.NewEncoder(out).Encode(rows)
	}
	if len(stats) == 0 {
		_, err := fmt.Fprintf(out, "No %s requests in the last %s.\n", what, since)
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', tabwriter.AlignRight)
	if by != "" {
		fmt.Fprint(w, "\t")
	}
	fmt.Fprintln(w, "REQUESTS\tERRORS\tP50\tP95\t")
	for _, s := range stats {
		if by != "" {
			group := s.Group
			if group == "" {
				group = "(none)"
			}
			fmt.Fprintf(w, "%s\t", group)
		}
		fmt.Fprintf(w, "%d\t%d\t%s\t%s\t\n", s.Requests, s.Errors, fmtDur(s.P50), fmtDur(s.P95))
	}
	return w.Flush()
}

func fmtCost(s store.Stat) string {
	cost := fmt.Sprintf("$%.4f", s.Cost)
	if s.Unpriced > 0 {
		cost += fmt.Sprintf(" (+%d unpriced)", s.Unpriced)
	}
	return cost
}

// printUserStats lists per-user totals; they come from daily sums, so
// there are no latency columns.
func printUserStats(out io.Writer, stats []store.Stat) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(w, "USER\tKEY\tREQUESTS\tERRORS\tTOKENS IN\tTOKENS OUT\tCOST\t")
	for _, s := range stats {
		key := s.Key
		if key == "" {
			key = "(passthrough)"
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d\t%s\t\n", s.Group, key, s.Requests, s.Errors, s.Input, s.Output, fmtCost(s))
	}
	return w.Flush()
}
