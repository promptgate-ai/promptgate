// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/version"
)

func newVersionCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print version and build information",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			info := version.Get()
			if asJSON {
				return json.NewEncoder(app.Out).Encode(info)
			}
			app.banner()
			_, err := fmt.Fprintln(app.Out, info)
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

type providerInfo struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	BaseURL string `json:"base_url"`
	Key     string `json:"key"`
	Default bool   `json:"default"`
}

type infoReport struct {
	Version   version.Info   `json:"version"`
	Config    string         `json:"config"`
	Loaded    bool           `json:"config_loaded"`
	DataDir   string         `json:"data_dir"`
	Listen    string         `json:"listen"`
	Metrics   string         `json:"metrics"` // URL, empty when off
	AuthMode  string         `json:"auth_mode"`
	Provider  string         `json:"default_provider"`
	Providers []providerInfo `json:"providers"`
}

func newInfoCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "info",
		Short: "Show the effective configuration, paths and providers",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			data, err := app.Paths.DataDir()
			if err != nil {
				return err
			}
			r := infoReport{
				Version: version.Get(), Config: l.path, Loaded: l.src.Loaded, DataDir: data,
				Listen: l.cfg.Server.Listen, AuthMode: string(l.cfg.Auth.Mode), Provider: l.providers.Default.Name,
			}
			if m := l.cfg.Metrics; m.Enabled() {
				r.Metrics = "http://" + m.Listen + m.Path
			}
			for _, p := range l.providers.All() {
				r.Providers = append(r.Providers, providerInfo{
					Name: p.Name, Type: p.Type, BaseURL: p.BaseURL, Key: keyStatus(p.HasServerKey(), p.APIKey, p.APIKeyEnv),
					Default: p == l.providers.Default,
				})
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(r)
			}
			app.banner()
			return printInfo(app, r)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func keyStatus(has bool, key, env string) string {
	switch {
	case has && key == "":
		return "not needed"
	case has:
		return "set"
	case env != "":
		return "missing ($" + env + ")"
	default:
		return "missing"
	}
}

func printInfo(app *App, r infoReport) error {
	cfgNote := ""
	if !r.Loaded {
		cfgNote = "  (not found — built-in defaults; run `promptgate setup`)"
	}
	w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, r.Version)
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Config\t%s%s\n", r.Config, cfgNote)
	fmt.Fprintf(w, "Data\t%s\n", r.DataDir)
	fmt.Fprintf(w, "Listen\t%s\n", r.Listen)
	if r.Metrics != "" {
		fmt.Fprintf(w, "Metrics\t%s\n", r.Metrics)
	}
	fmt.Fprintf(w, "Auth\t%s\n", r.AuthMode)
	fmt.Fprintf(w, "Provider\t%s (default)\n", r.Provider)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "PROVIDER\tTYPE\tBASE URL\tSERVER KEY")
	for _, p := range r.Providers {
		name := p.Name
		if p.Default {
			name += " *"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", name, p.Type, p.BaseURL, p.Key)
	}
	return w.Flush()
}
