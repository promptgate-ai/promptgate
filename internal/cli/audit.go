// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func newAuditCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Read, verify and export the audit trail",
		Long: "The audit trail records every change and sign-in — web UI, command line and\n" +
			"MCP control plane — signed into a hash chain, so an edited, deleted or\n" +
			"reordered entry shows. It lives in the request log.",
	}
	cmd.AddCommand(newAuditListCommand(app), newAuditVerifyCommand(app), newAuditExportCommand(app))
	return cmd
}

// auditFlags are the filters list and export share.
type auditFlags struct{ since, until, actor, action string }

func (f *auditFlags) add(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.since, "since", "", "only entries from then on: a duration (24h, 30d), a date or an RFC 3339 time")
	fl.StringVar(&f.until, "until", "", "only entries before then (same forms)")
	fl.StringVar(&f.actor, "actor", "", "only this actor, e.g. ui:admin, cli, mcp:ci-bot")
	fl.StringVar(&f.action, "action", "", "only this action, or a prefix such as key.*")
}

func (f *auditFlags) filter(now time.Time) (store.AuditFilter, error) {
	out := store.AuditFilter{Actor: f.actor, Action: f.action}
	var err error
	if out.Since, err = when(f.since, now); err != nil {
		return out, fmt.Errorf("--since: %w", err)
	}
	if out.Until, err = when(f.until, now); err != nil {
		return out, fmt.Errorf("--until: %w", err)
	}
	return out, nil
}

// when reads a point in time: a duration back from now, a date (local
// midnight) or an RFC 3339 time; "" is none.
func when(s string, now time.Time) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if d, err := config.ParseDuration(s); err == nil {
		return now.Add(-d.Std()), nil
	}
	if t, err := time.ParseInLocation(time.DateOnly, s, time.Local); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%q is neither a duration, a date (2006-01-02) nor an RFC 3339 time", s)
}

// openTrail opens the audit trail of the configured request log.
func (a *App) openTrail() (*audit.Log, error) {
	l, err := a.load()
	if err != nil {
		return nil, err
	}
	path, err := a.logPath(l.cfg)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, errors.New("the audit trail lives in the request log, and logging.store is off")
	}
	return a.openAudit(l.path, path, nil, nil)
}

func newAuditListCommand(app *App) *cobra.Command {
	var f auditFlags
	var limit int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show the newest entries",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			filter, err := f.filter(time.Now())
			if err != nil {
				return err
			}
			trail, err := app.openTrail()
			if err != nil {
				return err
			}
			defer trail.Close()
			rows, err := trail.Page(cmd.Context(), filter, limit)
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(app.Out)
				for _, r := range rows {
					if err := enc.Encode(audit.RecordOf(r)); err != nil {
						return err
					}
				}
				return nil
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintln(app.Out, "No audit entries.")
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "#\tTIME\tACTOR\tACTION\tDETAIL\tADDRESS")
			for _, r := range rows {
				fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", r.Seq, r.Time.Local().Format("2006-01-02 15:04:05"), r.Actor,
					r.Action, clipText(strings.Join(strings.Fields(r.Detail), " "), 80), r.IP)
			}
			return w.Flush()
		},
	}
	f.add(cmd)
	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "entries to show")
	cmd.Flags().BoolVar(&asJSON, "json", false, "one JSON object per line, with the chain's fields")
	return cmd
}

func newAuditVerifyCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check the hash chain; exit 1 when an entry was changed, deleted or moved",
		Long: "verify walks the audit trail from its first entry and checks each entry's\n" +
			"signature and its link to the one before. It needs the secret key that\n" +
			"signed them (secret.key next to the config, or PROMPTGATE_SECRET_KEY).\n" +
			"Note the head it prints: entries cut off after it can only be found by\n" +
			"comparing with an earlier head or an exported copy.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			trail, err := app.openTrail()
			if err != nil {
				return err
			}
			defer trail.Close()
			c, err := trail.Verify(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				err = json.NewEncoder(app.Out).Encode(map[string]any{"ok": c.OK(), "entries": c.Entries, "first": c.First,
					"last": c.Last, "head": hex.EncodeToString(c.Head), "legacy": c.Legacy, "unanchored": c.Unanchored,
					"pruned_through": c.PrunedTo, "broken_at": c.BrokenAt, "problem": c.Problem})
			} else {
				err = printCheck(app.Out, c)
			}
			if err == nil && !c.OK() {
				err = fmt.Errorf("the audit trail is broken at entry #%d", c.BrokenAt)
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func printCheck(w io.Writer, c store.AuditCheck) error {
	if !c.OK() {
		_, err := fmt.Fprintf(w, "Audit trail BROKEN at entry #%d: %s.\n(%d entries read, #%d–#%d)\n",
			c.BrokenAt, c.Problem, c.Entries, c.First, c.Last)
		return err
	}
	if c.Entries == 0 {
		_, err := fmt.Fprintln(w, "The audit trail is empty.")
		return err
	}
	if c.Unanchored == c.Entries {
		_, err := fmt.Fprintf(w, "%d entries from before v0.9, not signed yet: the next change (or gateway start) signs them.\n", c.Entries)
		return err
	}
	fmt.Fprintf(w, "Audit trail intact: %d entries, #%d–#%d.\n", c.Entries, c.First, c.Last)
	if c.PrunedTo > 0 {
		fmt.Fprintf(w, "Entries up to #%d were deleted by audit.retention.\n", c.PrunedTo)
	}
	if c.Legacy > 0 {
		fmt.Fprintf(w, "%d entries are from before v0.9, signed when the chain started.\n", c.Legacy)
	}
	_, err := fmt.Fprintf(w, "Head: #%d %s\n", c.Last, hex.EncodeToString(c.Head))
	return err
}

func newAuditExportCommand(app *App) *cobra.Command {
	var f auditFlags
	var format, output string
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write entries with every field as JSON lines or CSV, oldest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			filter, err := f.filter(time.Now())
			if err != nil {
				return err
			}
			if format != audit.FormatJSONL && format != audit.FormatCSV {
				return fmt.Errorf("--format: %q is not jsonl or csv", format)
			}
			trail, err := app.openTrail()
			if err != nil {
				return err
			}
			defer trail.Close()
			out := app.Out
			if output != "" && output != "-" {
				file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
				if err != nil {
					return err
				}
				defer file.Close()
				out = file
			}
			n, err := trail.Export(cmd.Context(), out, format, filter)
			if err != nil {
				return err
			}
			trail.Recorder()(cmd.Context(), audit.Entry{Actor: "cli", Action: "audit.exported",
				Detail: fmt.Sprintf("%d entries as %s", n, format)})
			if out != app.Out {
				fmt.Fprintf(app.Err, "%d entries written to %s.\n", n, output)
			}
			return nil
		},
	}
	f.add(cmd)
	cmd.Flags().StringVar(&format, "format", audit.FormatJSONL, "jsonl or csv")
	cmd.Flags().StringVarP(&output, "output", "o", "", "write to this file (created, never overwritten) instead of stdout")
	return cmd
}
