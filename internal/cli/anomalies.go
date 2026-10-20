// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/anomaly"
)

func newAnomaliesCommand(app *App) *cobra.Command {
	var since time.Duration
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "anomalies",
		Short: "List endpoint anomalies: error rate, latency or spend far above the usual",
		Long: "A running gateway compares each AI Gateway endpoint's last five minutes\n" +
			"with its five-minute windows of the past week (median and MAD) and\n" +
			"records error rates, p95 latencies and spend far above the usual.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, _, err := app.openLog()
			if err != nil {
				return err
			}
			defer r.Close()
			as, err := r.Anomalies(cmd.Context(), time.Now().Add(-since))
			if err != nil {
				return err
			}
			if asJSON {
				type row struct {
					Time      time.Time `json:"time"`
					Endpoint  string    `json:"endpoint"`
					Signal    string    `json:"signal"`
					Value     float64   `json:"value"`
					Usual     float64   `json:"usual"`
					Threshold float64   `json:"threshold"`
					Requests  int64     `json:"requests"`
				}
				out := []row{}
				for _, a := range as {
					out = append(out, row{a.Bucket, a.Endpoint, a.Signal, a.Value, a.Median, a.Threshold, a.Requests})
				}
				return json.NewEncoder(app.Out).Encode(out)
			}
			if len(as) == 0 {
				_, err := fmt.Fprintf(app.Out, "No anomalies in the last %s.\n", since)
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "WINDOW\tENDPOINT\tSIGNAL\tVALUE\tUSUAL\tTHRESHOLD\tREQUESTS")
			for _, a := range as {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\n", a.Bucket.Format("2006-01-02 15:04"), a.Endpoint, a.Signal,
					signalValue(a.Signal, a.Value), signalValue(a.Signal, a.Median), signalValue(a.Signal, a.Threshold), a.Requests)
			}
			return w.Flush()
		},
	}
	cmd.Flags().DurationVar(&since, "since", 24*time.Hour, "how far back to list")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func signalValue(signal string, v float64) string {
	switch signal {
	case anomaly.ErrorRate:
		return fmt.Sprintf("%.1f %%", 100*v)
	case anomaly.LatencyP95:
		return fmtDur(time.Duration(v * float64(time.Second)))
	}
	return fmt.Sprintf("$%.4f", v)
}
