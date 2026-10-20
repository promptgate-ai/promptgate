// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/endpoint"
)

func newEndpointsCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "endpoints",
		Short: "List and inspect AI Gateway endpoints",
		Long: "Endpoints are named prompts: the config owns system prompt, template,\n" +
			"model and parameters, clients send variables. They live under endpoints:\n" +
			"in the config or as one <name>.yaml each in endpoints_dir (default\n" +
			"endpoints/ next to the config); a running gateway reloads them.",
	}
	cmd.AddCommand(newEndpointsList(app), newEndpointsShow(app), newEndpointsHistory(app), newEndpointsDiff(app))
	return cmd
}

// openEndpoints loads the config and compiles its endpoints.
func (a *App) openEndpoints() (*endpoint.Set, string, error) {
	l, err := a.load()
	if err != nil {
		return nil, "", err
	}
	loc, _ := l.cfg.Budgets.Location() // validated on load
	set, err := endpoint.CompileAll(l.cfg.Endpoints, loc)
	return set, l.src.EndpointsPath, err
}

type endpointRow struct {
	Name      string   `json:"name"`
	Model     string   `json:"model"`
	Variables []string `json:"variables"`
	Stream    bool     `json:"stream"`
	Version   string   `json:"version"`
	Status    string   `json:"status"`
	Source    string   `json:"source"`
}

func rowOf(e *endpoint.Endpoint, dir string) endpointRow {
	r := endpointRow{Name: e.Slug, Model: e.Config.Model, Variables: []string{}, Stream: e.Stream,
		Version: e.Version, Status: "active", Source: "config"}
	for _, v := range e.Vars {
		r.Variables = append(r.Variables, v.Name)
	}
	if e.Config.Disabled {
		r.Status = "disabled"
	}
	for _, ext := range []string{".yaml", ".yml"} {
		if _, err := os.Stat(filepath.Join(dir, e.Slug+ext)); err == nil {
			r.Source = filepath.Join(filepath.Base(dir), e.Slug+ext)
		}
	}
	return r
}

func newEndpointsList(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List endpoints with model, variables and version",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			set, dir, err := app.openEndpoints()
			if err != nil {
				return err
			}
			rows := []endpointRow{}
			for _, e := range set.All() {
				rows = append(rows, rowOf(e, dir))
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(rows)
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintf(app.Out, "No endpoints yet — add them under endpoints: or as files in %s.\n", dir)
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tMODEL\tINPUT\tVERSION\tSTATUS\tSOURCE")
			for _, r := range rows {
				input := "messages"
				if len(r.Variables) > 0 {
					input = strings.Join(r.Variables, ", ")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.Model, input, r.Version, r.Status, r.Source)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func newEndpointsShow(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <name>",
		Short: "Show one endpoint: prompts, variables and parameters",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			set, dir, err := app.openEndpoints()
			if err != nil {
				return err
			}
			e, ok := set.Get(args[0])
			if !ok {
				return fmt.Errorf("no endpoint named %q", args[0])
			}
			printEndpoint(app, e, rowOf(e, dir))
			return nil
		},
	}
}

func printEndpoint(app *App, e *endpoint.Endpoint, r endpointRow) {
	c := e.Config
	out := app.Out
	fmt.Fprintf(out, "%s  (version %s, %s, from %s)\n", e.Slug, e.Version, r.Status, r.Source)
	if c.Description != "" {
		fmt.Fprintf(out, "  %s\n", c.Description)
	}
	fmt.Fprintf(out, "\nmodel   %s\nstream  %v\n", c.Model, e.Stream)
	if len(c.Params) > 0 {
		keys := make([]string, 0, len(c.Params))
		for k := range c.Params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			raw, _ := json.Marshal(c.Params[k])
			parts[i] = k + "=" + string(raw)
		}
		fmt.Fprintf(out, "params  %s\n", strings.Join(parts, " "))
	}
	if len(c.ClientParams) > 0 {
		fmt.Fprintf(out, "clients may set  %s\n", strings.Join(c.ClientParams, ", "))
	}
	if len(e.Vars) > 0 {
		fmt.Fprintln(out, "\nvariables")
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, v := range e.Vars {
			fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", v.Name, v.Type, required(v), c.Variables[v.Name].Description)
		}
		_ = w.Flush()
	} else {
		fmt.Fprintln(out, "\ninput   messages (no variables)")
	}
	for _, p := range []struct{ name, text string }{{"system", c.System}, {"template", c.Template}} {
		if p.text != "" {
			fmt.Fprintf(out, "\n%s\n  %s\n", p.name, strings.ReplaceAll(strings.TrimRight(p.text, "\n"), "\n", "\n  "))
		}
	}
}

func required(v endpoint.Var) string {
	switch {
	case v.HasDefault:
		return "default " + fmt.Sprintf("%q", v.Default)
	case v.Required:
		return "required"
	}
	return "optional"
}
