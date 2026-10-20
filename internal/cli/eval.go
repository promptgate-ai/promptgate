// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// evalFile is evals/<endpoint>.yaml: cases sent to the endpoint and what
// their answers must satisfy.
type evalFile struct {
	Cases []evalCase `yaml:"cases"`
}

type evalCase struct {
	Name      string           `yaml:"name"`
	Variables map[string]any   `yaml:"variables"`
	Messages  []map[string]any `yaml:"messages"`
	Expect    evalExpect       `yaml:"expect"`
}

type evalExpect struct {
	Status          int             `yaml:"status"` // default 200
	Contains        []string        `yaml:"contains"`
	NotContains     []string        `yaml:"not_contains"`
	Matches         string          `yaml:"matches"`
	MaxLatency      config.Duration `yaml:"max_latency"`
	MaxOutputTokens int64           `yaml:"max_output_tokens"`
}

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
				file = filepath.Join(filepath.Dir(l.path), "evals", name+".yaml")
			}
			cases, err := readEvals(file)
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

func readEvals(path string) ([]evalCase, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var f evalFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.Cases) == 0 {
		return nil, fmt.Errorf("%s: no cases", path)
	}
	for i, c := range f.Cases {
		if c.Name == "" {
			f.Cases[i].Name = fmt.Sprintf("case %d", i+1)
		}
		if c.Expect.Matches != "" {
			if _, err := regexp.Compile(c.Expect.Matches); err != nil {
				return nil, fmt.Errorf("%s: %s: matches: %w", path, f.Cases[i].Name, err)
			}
		}
	}
	return f.Cases, nil
}

func runCase(g *localGateway, endpoint string, c evalCase) (evalResult, error) {
	req := map[string]any{}
	if c.Variables != nil {
		req["variables"] = c.Variables
	}
	if c.Messages != nil {
		req["messages"] = c.Messages
	}
	body, err := json.Marshal(req)
	if err != nil {
		return evalResult{}, fmt.Errorf("%s: %w", c.Name, err)
	}
	res, err := g.post("/gw/"+endpoint, body)
	if err != nil {
		return evalResult{}, err
	}
	r := evalResult{Name: c.Name, call: res, LatencyMs: ms(res.Latency)}
	r.Problems = c.Expect.check(res)
	r.Pass = len(r.Problems) == 0
	return r, nil
}

func (e evalExpect) check(c call) []string {
	var p []string
	want := e.Status
	if want == 0 {
		want = 200
	}
	if c.Status != want {
		p = append(p, fmt.Sprintf("status %d, want %d: %s", c.Status, want, c.Answer))
	}
	low := strings.ToLower(c.Answer)
	for _, s := range e.Contains {
		if !strings.Contains(low, strings.ToLower(s)) {
			p = append(p, "missing "+quoteText(s))
		}
	}
	for _, s := range e.NotContains {
		if strings.Contains(low, strings.ToLower(s)) {
			p = append(p, "contains "+quoteText(s))
		}
	}
	if e.Matches != "" && !regexp.MustCompile(e.Matches).MatchString(c.Answer) {
		p = append(p, "does not match "+e.Matches)
	}
	if e.MaxLatency > 0 && c.Latency > e.MaxLatency.Std() {
		p = append(p, fmt.Sprintf("took %s, max %s", fmtDur(c.Latency), e.MaxLatency))
	}
	if e.MaxOutputTokens > 0 && c.Output > e.MaxOutputTokens {
		p = append(p, fmt.Sprintf("%d output tokens, max %d", c.Output, e.MaxOutputTokens))
	}
	return p
}

func quoteText(s string) string { return fmt.Sprintf("%q", s) }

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
