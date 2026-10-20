// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/promptgate-ai/promptgate/internal/evals"
	"github.com/spf13/cobra"
)

type evalResult struct {
	Name     string   `json:"name"`
	Pass     bool     `json:"pass"`
	Problems []string `json:"problems,omitempty"`
	call
	LatencyMs float64 `json:"latency_ms"`
}

func newEvalCommand(app *App) *cobra.Command {
	var file, providerKey string
	var minPass float64
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "eval <endpoint>",
		Short: "Run an endpoint's test cases and check the answers",
		Long: "eval sends the cases in evals/<endpoint>.yaml (next to the config, or\n" +
			"--file) through the gateway's current config — real providers, no\n" +
			"running gateway needed — and checks each answer: status, contains,\n" +
			"not_contains, matches, max_latency, max_output_tokens. It exits 1 when\n" +
			"fewer than --min-pass of the cases pass, so it can gate CI.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			name := args[0]
			if _, ok := l.cfg.Endpoints[name]; !ok {
				return fmt.Errorf("no endpoint named %q", name)
			}
			if file == "" {
				file = evals.Path(l.path, name)
			}
			cases, err := evals.Read(file)
			if err != nil {
				return err
			}
			g, err := app.startGateway(l.cfg, providerKey)
			if err != nil {
				return err
			}
			defer g.stop()
			results := make([]evalResult, 0, len(cases))
			for _, c := range cases {
				r, err := runCase(g, name, c)
				if err != nil {
					return err
				}
				results = append(results, r)
			}
			return reportEvals(app, results, minPass, asJSON)
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "eval file (default evals/<endpoint>.yaml next to the config)")
	cmd.Flags().Float64Var(&minPass, "min-pass", 1, "share of cases that must pass, 0–1")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print results as JSON")
	cmd.Flags().StringVar(&providerKey, "provider-key", "", "send this provider key (passthrough) when the config has no server-side key")
	return cmd
}

func runCase(g *localGateway, endpoint string, c evals.Case) (evalResult, error) {
	body, err := c.Body()
	if err != nil {
		return evalResult{}, err
	}
	res, err := g.post("/gw/"+endpoint, body)
	if err != nil {
		return evalResult{}, err
	}
	r := evalResult{Name: c.Name, call: res, LatencyMs: ms(res.Latency)}
	r.Problems = c.Expect.Check(evals.Outcome{Status: res.Status, Answer: res.Answer, Latency: res.Latency, Output: res.Output})
	r.Pass = len(r.Problems) == 0
	return r, nil
}

func reportEvals(app *App, results []evalResult, minPass float64, asJSON bool) error {
	passed := 0
	for _, r := range results {
		if r.Pass {
			passed++
		}
	}
	rate := float64(passed) / float64(len(results))
	if asJSON {
		if err := json.NewEncoder(app.Out).Encode(map[string]any{"passed": passed, "total": len(results),
			"pass_rate": rate, "results": results}); err != nil {
			return err
		}
	} else {
		w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
		for _, r := range results {
			mark := "PASS"
			if !r.Pass {
				mark = "FAIL"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d→%d tok\t%s\n", mark, r.Name, fmtDur(r.Latency), r.Input, r.Output, strings.Join(r.Problems, "; "))
		}
		_ = w.Flush()
		fmt.Fprintf(app.Out, "\n%d/%d passed (%.0f %%)\n", passed, len(results), 100*rate)
	}
	if rate < minPass {
		return fmt.Errorf("pass rate %.0f %% is below --min-pass %.0f %%", 100*rate, 100*minPass)
	}
	return nil
}
