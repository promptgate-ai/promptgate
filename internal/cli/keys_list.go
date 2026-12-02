// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
)

type keyRow struct {
	Name      string                        `json:"name"`
	Source    string                        `json:"source"`
	Providers []string                      `json:"providers"`
	Endpoints []string                      `json:"endpoints"`
	MCP       []string                      `json:"mcp"`
	APIs      []string                      `json:"apis"`
	Control   string                        `json:"control"`
	Access    map[string]config.AccessLevel `json:"access,omitempty"`
	Approve   string                        `json:"approve,omitempty"`
	Users     string                        `json:"users"`
	Status    string                        `json:"status"`
}

func newKeysList(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List keys (never their secrets)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			kf, err := app.openKeys()
			if err != nil {
				return err
			}
			rows := []keyRow{}
			for _, k := range l.cfg.Keys {
				src := "keys file"
				if slices.Contains(kf.inline, k.Name) {
					src = "config"
				}
				status := "active"
				if k.Disabled {
					status = "revoked"
				}
				users := string(k.Users)
				if users == "" {
					users = string(config.UsersOptional)
				}
				control := string(k.Control)
				if control == "" {
					control = string(config.ControlNone)
				}
				rows = append(rows, keyRow{Name: k.Name, Source: src, Providers: k.Providers, Endpoints: k.Endpoints, MCP: k.MCP, APIs: k.APIs,
					Control: control, Access: k.Access, Approve: string(k.Approve), Users: users, Status: status})
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(rows)
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintln(app.Out, "No keys yet — create one with `promptgate keys create <name>`.")
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tSTATUS\tPROVIDERS\tENDPOINTS\tMCP\tAPIS\tACCESS\tCONTROL\tUSERS\tSOURCE")
			for _, r := range rows {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.Status, allOr(r.Providers), allOr(r.Endpoints), allOr(r.MCP),
					allOr(r.APIs), accessText(r.Access, r.Approve), r.Control, r.Users, r.Source)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

// parseAccess reads --access "ref=level" flags.
func parseAccess(flags []string) (map[string]config.AccessLevel, error) {
	access, err := config.ParseAccess(flags)
	if err != nil {
		return nil, fmt.Errorf("--access %w", err)
	}
	return access, nil
}

// accessText is a key's access map and approvals in one column: full
// when unset.
func accessText(access map[string]config.AccessLevel, approve string) string {
	s := string(config.AccessFull)
	if len(access) > 0 {
		s = strings.Join(config.AccessEntries(access), ",")
	}
	if approve != "" && approve != string(config.ApproveOff) {
		s += " approve:" + approve
	}
	return s
}
