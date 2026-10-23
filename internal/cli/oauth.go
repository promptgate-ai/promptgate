// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/oauth/presets"
)

func newOAuthCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "oauth",
		Short: "OAuth connections for the API Gateway and MCP servers",
		Long: "PromptGate holds OAuth tokens for the APIs and MCP servers behind it,\n" +
			"so callers never see them. Connections are configured under oauth.connections.",
	}
	cmd.AddCommand(newOAuthPresetsCommand(app), newOAuthListCommand(app), newOAuthConnectCommand(app),
		newOAuthRefreshCommand(app), newOAuthDisconnectCommand(app), newOAuthPruneCommand(app))
	return cmd
}

func newOAuthPresetsCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "presets [name]",
		Short: "List the built-in OAuth providers, or show one",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			all := presets.All()
			if len(args) == 1 {
				p, ok := presets.Get(args[0])
				if !ok {
					return fmt.Errorf("no preset %q (see: promptgate oauth presets)", args[0])
				}
				all = []presets.Preset{p}
			}
			if asJSON {
				type field struct{ Pattern, Hint string }
				type row struct {
					Name, Title, Category, AuthorizeURL, TokenURL, RefreshURL, RevokeURL, APIURL, Docs, TokenAuth string
					Scopes                                                                                        []string
					PKCE                                                                                          bool
					Params                                                                                        map[string]string `json:",omitempty"`
					Fields                                                                                        map[string]field  `json:",omitempty"`
				}
				out := make([]row, 0, len(all))
				for _, p := range all {
					r := row{p.Name, p.Title, p.Category, p.AuthorizeURL, p.TokenURL, p.RefreshURL, p.RevokeURL, p.APIURL, p.Docs,
						p.TokenAuth, p.Scopes, p.PKCE, p.Params, nil}
					for n, f := range p.Fields {
						if r.Fields == nil {
							r.Fields = map[string]field{}
						}
						r.Fields[n] = field{f.Pattern, f.Hint}
					}
					out = append(out, r)
				}
				enc := json.NewEncoder(app.Out)
				enc.SetIndent("", "  ")
				return enc.Encode(out)
			}
			if len(args) == 1 {
				return printPreset(app, all[0])
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "PRESET\tPROVIDER\tCATEGORY\tCONFIG")
			for _, p := range all {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.Name, p.Title, p.Category, strings.Join(slices.Sorted(maps.Keys(p.Fields)), ", "))
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func printPreset(app *App, p presets.Preset) error {
	w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
	pkce := "yes (S256)"
	if !p.PKCE {
		pkce = "no"
	}
	for _, kv := range [][2]string{
		{"preset", p.Name}, {"provider", p.Title}, {"authorize", p.AuthorizeURL}, {"token", p.TokenURL},
		{"refresh", p.RefreshURL}, {"revoke", p.RevokeURL}, {"API", p.APIURL}, {"scopes", p.Scope(p.Scopes)},
		{"PKCE", pkce}, {"client auth", p.TokenAuth}, {"docs", p.Docs},
	} {
		if kv[1] != "" {
			fmt.Fprintf(w, "%s\t%s\n", kv[0], kv[1])
		}
	}
	for _, f := range slices.Sorted(maps.Keys(p.Fields)) {
		fmt.Fprintf(w, "config.%s\t%s (%s)\n", f, p.Fields[f].Hint, p.Fields[f].Pattern)
	}
	return w.Flush()
}
