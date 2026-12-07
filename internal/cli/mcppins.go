// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// openPins opens the tool pins in the request log.
func (a *App) openPins() (*store.PinStore, string, error) {
	l, err := a.load()
	if err != nil {
		return nil, "", err
	}
	logPath, err := a.logPath(l.cfg)
	if err != nil {
		return nil, "", err
	}
	if logPath == "" {
		return nil, "", errors.New("tool pins live in the request log, and logging.store is off")
	}
	st, err := store.OpenPins(logPath)
	return st, logPath, err
}

// splitTool reads "server" or "server/tool".
func splitTool(arg string) (server, tool string) {
	server, tool, _ = strings.Cut(arg, "/")
	return server, tool
}

func newMCPPinsCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "pins [server]",
		Short: "Show the pinned tool definitions and the changes waiting to be accepted",
		Long: "Every MCP tool is pinned with its definition when the gateway first\n" +
			"sees it. A server that later changes a tool's name, description,\n" +
			"schemas or annotations shows up here as changed; with pin: on the\n" +
			"tool is held back until you accept it with promptgate mcp accept.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, _, err := app.openPins()
			if err != nil {
				return err
			}
			defer st.Close()
			server := ""
			if len(args) == 1 {
				server = args[0]
			}
			pins, err := st.Pins(cmd.Context(), server)
			if err != nil {
				return err
			}
			if asJSON {
				return writePinsJSON(cmd, pins)
			}
			if len(pins) == 0 {
				fmt.Fprintln(app.Out, "No tools pinned yet - the gateway pins them when it first lists a server's tools.")
				return nil
			}
			tw := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "SERVER\tTOOL\tSTATE\tSINCE")
			changed := 0
			for _, p := range pins {
				state, since := "pinned", p.Seen
				if !p.Accepted.IsZero() {
					state, since = "accepted by "+p.AcceptedBy, p.Accepted
				}
				if p.Pending != "" {
					state, since = "CHANGED - waiting", p.PendingAt
					changed++
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Server, p.Tool, state, since.Local().Format(time.DateTime))
			}
			tw.Flush()
			if changed > 0 {
				fmt.Fprintf(app.Out, "\n%d changed - see the difference with: promptgate mcp pins <server> --json\n"+
					"accept with: promptgate mcp accept <server>/<tool> (or <server> for all of them)\n", changed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON, with the accepted and the changed definitions")
	return cmd
}

func writePinsJSON(cmd *cobra.Command, pins []store.Pin) error {
	type out struct {
		Server     string          `json:"server"`
		Tool       string          `json:"tool"`
		Hash       string          `json:"hash"`
		Definition json.RawMessage `json:"definition"`
		Seen       time.Time       `json:"seen"`
		Accepted   *time.Time      `json:"accepted,omitempty"`
		AcceptedBy string          `json:"accepted_by,omitempty"`
		Changed    json.RawMessage `json:"changed,omitempty"`
		ChangedAt  *time.Time      `json:"changed_at,omitempty"`
	}
	list := []out{}
	for _, p := range pins {
		o := out{Server: p.Server, Tool: p.Tool, Hash: p.Hash, Definition: json.RawMessage(p.Definition), Seen: p.Seen, AcceptedBy: p.AcceptedBy}
		if !p.Accepted.IsZero() {
			o.Accepted = &p.Accepted
		}
		if p.Pending != "" {
			o.Changed, o.ChangedAt = json.RawMessage(p.PendingDef), &p.PendingAt
		}
		list = append(list, o)
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(list)
}

func newMCPAcceptCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "accept <server>[/<tool>]",
		Short: "Accept a changed tool definition, so a server with pin: on offers the tool again",
		Long: "Makes the changed definition of one tool - or of every changed tool\n" +
			"of a server - the pinned one. Read the change first:\n" +
			"promptgate mcp pins <server> --json. A running gateway applies it\n" +
			"within two seconds; the accept is recorded in the audit trail.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, logPath, err := app.openPins()
			if err != nil {
				return err
			}
			defer st.Close()
			server, tool := splitTool(args[0])
			tools, err := st.Accept(cmd.Context(), server, tool, "cli", time.Now())
			if errors.Is(err, store.ErrNothingPending) {
				return fmt.Errorf("%s: %w", args[0], err)
			}
			if err != nil {
				return err
			}
			for _, t := range tools {
				app.recordCLIAt(cmd.Context(), logPath, "tool.accepted", server+"/"+t)
				fmt.Fprintf(app.Out, "accepted %s/%s\n", server, t)
			}
			return nil
		},
	}
}

func newMCPUnpinCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "unpin <server>[/<tool>]",
		Short: "Drop the pins of a server or tool; the gateway pins them afresh as next seen",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, logPath, err := app.openPins()
			if err != nil {
				return err
			}
			defer st.Close()
			server, tool := splitTool(args[0])
			n, err := st.Forget(cmd.Context(), server, tool)
			if err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("%s: nothing pinned", args[0])
			}
			app.recordCLIAt(cmd.Context(), logPath, "tool.unpinned", args[0])
			fmt.Fprintf(app.Out, "unpinned %d tool(s) of %s\n", n, args[0])
			return nil
		},
	}
}
