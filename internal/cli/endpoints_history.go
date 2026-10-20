// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/store"
)

func newEndpointsHistory(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "history <name>",
		Short: "List the versions of an endpoint the gateway has loaded",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			vs, err := app.versions(cmd, args[0])
			if err != nil {
				return err
			}
			if asJSON {
				type row struct {
					Version   string `json:"version"`
					FirstSeen string `json:"first_seen"`
					Requests  int64  `json:"requests"`
				}
				out := []row{}
				for _, v := range vs {
					out = append(out, row{v.Version, v.FirstSeen.Format("2006-01-02T15:04:05Z07:00"), v.Requests})
				}
				return json.NewEncoder(app.Out).Encode(out)
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "VERSION\tFIRST SEEN\tREQUESTS")
			for _, v := range vs {
				fmt.Fprintf(w, "%s\t%s\t%d\n", v.Version, v.FirstSeen.Format("2006-01-02 15:04:05"), v.Requests)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func newEndpointsDiff(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "diff <name> [from] [to]",
		Short: "Show what changed between two versions (default: the last change)",
		Long: "diff compares two versions of an endpoint from its history, by\n" +
			"version or a prefix of it; without versions, the newest with the one\n" +
			"before it. Restoring an old version is a change to the YAML (or Git).",
		Args: cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			vs, err := app.versions(cmd, args[0])
			if err != nil {
				return err
			}
			if len(vs) < 2 && len(args) < 3 {
				return fmt.Errorf("endpoint %s has only one version so far", args[0])
			}
			from, to := vs[min(1, len(vs)-1)], vs[0]
			for i, want := range args[1:] {
				v, err := pickVersion(vs, want)
				if err != nil {
					return err
				}
				if i == 0 {
					from = v
				} else {
					to = v
				}
			}
			fmt.Fprintf(app.Out, "--- %s %s (%s)\n+++ %s %s (%s)\n", args[0], from.Version, from.FirstSeen.Format("2006-01-02 15:04"),
				args[0], to.Version, to.FirstSeen.Format("2006-01-02 15:04"))
			for _, l := range diffLines(asYAML(from.Config), asYAML(to.Config)) {
				fmt.Fprintln(app.Out, l)
			}
			return nil
		},
	}
}

func (a *App) versions(cmd *cobra.Command, name string) ([]store.Version, error) {
	r, _, err := a.openLog()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	vs, err := r.History(cmd.Context(), name)
	if err == nil && len(vs) == 0 {
		err = fmt.Errorf("no versions of endpoint %q recorded yet — they are recorded when the gateway loads them", name)
	}
	return vs, err
}

func pickVersion(vs []store.Version, prefix string) (store.Version, error) {
	var found []store.Version
	for _, v := range vs {
		if strings.HasPrefix(v.Version, prefix) {
			found = append(found, v)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return store.Version{}, fmt.Errorf("no version %q", prefix)
	}
	return store.Version{}, fmt.Errorf("version %q is ambiguous", prefix)
}

// asYAML renders a stored definition as YAML lines, keys sorted.
func asYAML(cfg []byte) []string {
	var v any
	if json.Unmarshal(cfg, &v) != nil {
		return strings.Split(string(cfg), "\n")
	}
	out, _ := yaml.Marshal(v)
	return strings.Split(strings.TrimRight(string(out), "\n"), "\n")
}

// diffLines is a line diff (longest common subsequence): "  " kept,
// "- " removed, "+ " added.
func diffLines(a, b []string) []string {
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			out = append(out, "  "+a[i])
			i, j = i+1, j+1
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, "- "+a[i])
			i++
		default:
			out = append(out, "+ "+b[j])
			j++
		}
	}
	return out
}
