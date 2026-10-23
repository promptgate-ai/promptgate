// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/apigw"
	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

func newAPIsCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apis",
		Short: "The HTTP APIs behind the API Gateway",
		Long:  "The API Gateway serves the APIs under apis on <mount>/<api>/<path>.",
	}
	cmd.AddCommand(newAPIsListCommand(app), newAPIsCallCommand(app))
	return cmd
}

func newAPIsListCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the APIs: base URL, methods, credentials, SSRF exemption",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			cfg := l.cfg
			type row struct {
				Name     string   `json:"name"`
				Route    string   `json:"route"`
				URL      string   `json:"url"`
				Methods  []string `json:"methods"`
				Auth     string   `json:"auth"` // oauth:<conn>, header, none
				Private  bool     `json:"private"`
				Disabled bool     `json:"disabled"`
			}
			rows := []row{}
			for _, n := range slices.Sorted(maps.Keys(cfg.APIs)) {
				a := cfg.APIs[n]
				r := row{Name: n, Route: cfg.Surfaces.APIGateway.Mount + "/" + n + "/…", URL: a.URL, Methods: a.Methods,
					Auth: "none", Private: a.Private, Disabled: a.Disabled}
				switch {
				case a.OAuth != "":
					r.Auth = "oauth:" + a.OAuth
				case len(a.Headers.Set) > 0:
					r.Auth = "headers (" + strings.Join(slices.Sorted(maps.Keys(a.Headers.Set)), ", ") + ")"
				}
				rows = append(rows, r)
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(rows)
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintln(app.Out, "No APIs configured — add them under apis (see docs/api-gateway.md).")
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "API\tROUTE\tURL\tMETHODS\tCREDENTIALS\tNOTE")
			for _, r := range rows {
				note := ""
				if r.Private {
					note = "private"
				}
				if r.Disabled {
					note = strings.TrimSpace(note + " disabled")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.Route, r.URL, allOr(r.Methods), r.Auth, note)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func newAPIsCallCommand(app *App) *cobra.Command {
	var data string
	var headers []string
	var include bool
	cmd := &cobra.Command{
		Use:   "call <api> <METHOD> <path>",
		Short: "Send one request through the API Gateway's rules, in-process",
		Long: "Runs the request as the gateway would — header policy, guardrails, SSRF check, OAuth token —\n" +
			"without a running gateway or a pg_ key, and prints the API's answer. Exit 1 on a status of 400 or more.",
		Example: "  promptgate apis call github GET /user/repos\n  promptgate apis call billing POST /invoices -d '{\"n\":1}' -H 'Content-Type: application/json'",
		Args:    cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, a []string) error {
			snap, err := app.rebuild()
			if err != nil {
				return err
			}
			name, method, path := a[0], strings.ToUpper(a[1]), a[2]
			if _, ok := snap.Config.APIs[name]; !ok {
				return fmt.Errorf("no API %q in apis", name)
			}
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			o := apigw.Options{Snapshot: func() *snapshot.Snapshot { return snap }}
			if logPath, err := app.logPath(snap.Config); err == nil && logPath != "" {
				tokens, closeFn, err := app.openOAuth(func() *config.Config { return snap.Config }, app.configPath, logPath, slog.New(slog.DiscardHandler), nil)
				if err == nil {
					defer closeFn()
					if tokens != nil {
						o.Tokens = tokens
					}
				}
			}
			gw := apigw.New(o)
			defer gw.Close()
			var body io.Reader
			if data != "" {
				body = strings.NewReader(data)
			}
			req := httptest.NewRequestWithContext(cmd.Context(), method, snap.Config.Surfaces.APIGateway.Mount+"/"+name+path, body)
			for _, h := range headers {
				k, v, ok := strings.Cut(h, ":")
				if !ok {
					return fmt.Errorf("-H %q: use Name: value", h)
				}
				req.Header.Add(strings.TrimSpace(k), strings.TrimSpace(v))
			}
			rec := httptest.NewRecorder()
			gw.ServeAs(rec, req, &auth.Key{Name: "cli"})
			res := rec.Result()
			if include {
				fmt.Fprintf(app.Out, "HTTP %d\n", res.StatusCode)
				for _, k := range slices.Sorted(maps.Keys(res.Header)) {
					fmt.Fprintf(app.Out, "%s: %s\n", k, strings.Join(res.Header[k], ", "))
				}
				fmt.Fprintln(app.Out)
			}
			if _, err := io.Copy(app.Out, res.Body); err != nil {
				return err
			}
			if res.StatusCode >= http.StatusBadRequest {
				return fmt.Errorf("the request answered %d", res.StatusCode)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&data, "data", "d", "", "request body")
	cmd.Flags().StringArrayVarP(&headers, "header", "H", nil, "request header, Name: value (repeatable)")
	cmd.Flags().BoolVarP(&include, "include", "i", false, "print the status and headers too")
	return cmd
}
