// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// oauthEnv is what the oauth commands work with.
type oauthEnv struct {
	cfg   *config.Config
	m     *oauth.Manager
	store *store.OAuthStore
	close func()
}

func (a *App) oauthEnv() (*oauthEnv, error) {
	l, err := a.load()
	if err != nil {
		return nil, err
	}
	logPath, err := a.logPath(l.cfg)
	if err != nil {
		return nil, err
	}
	if logPath == "" {
		return nil, errors.New("OAuth tokens live in the request log, and logging.store is off")
	}
	m, closeFn, err := a.openOAuth(func() *config.Config { return l.cfg }, l.path, logPath, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		return nil, err
	}
	st, err := store.OpenOAuth(logPath)
	if err != nil {
		closeFn()
		return nil, err
	}
	return &oauthEnv{cfg: l.cfg, m: m, store: st, close: func() { _ = st.Close(); closeFn() }}, nil
}

func newOAuthListCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show every connection: connected, expiring, needing a reconnect",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			e, err := app.oauthEnv()
			if err != nil {
				return err
			}
			defer e.close()
			sts, err := oauth.Statuses(cmd.Context(), e.cfg, e.store)
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(sts)
			}
			if len(sts) == 0 {
				_, err := fmt.Fprintln(app.Out, "No OAuth connections (oauth.connections) — see promptgate oauth presets.")
				return err
			}
			return printStatuses(app.Out, sts)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func printStatuses(out io.Writer, sts []oauth.Status) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "CONNECTION\tPRESET\tSTATE\tEXPIRES\tNOTE")
	for _, s := range sts {
		exp, note := "-", s.Error
		if !s.ExpiresAt.IsZero() {
			exp = s.ExpiresAt.Local().Format("2006-01-02 15:04")
		}
		if s.Orphan {
			note = "not in the config any more — promptgate oauth prune deletes it"
		}
		preset := s.Preset
		if preset == "" {
			preset = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Name, preset, s.State, exp, note)
	}
	return w.Flush()
}

func newOAuthDisconnectCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "disconnect <name>",
		Short: "Revoke a connection's tokens at the provider and forget them",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := app.oauthEnv()
			if err != nil {
				return err
			}
			defer e.close()
			if err := e.m.Disconnect(cmd.Context(), args[0]); err != nil {
				return err
			}
			app.recordCLI(cmd.Context(), e.cfg, "oauth.disconnected", args[0])
			_, err = fmt.Fprintf(app.Out, "%s disconnected.\n", args[0])
			return err
		},
	}
}

func newOAuthRefreshCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "refresh <name>",
		Short: "Renew a connection's access token now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := app.oauthEnv()
			if err != nil {
				return err
			}
			defer e.close()
			if err := e.m.Refresh(cmd.Context(), args[0]); err != nil {
				return err
			}
			app.recordCLI(cmd.Context(), e.cfg, "oauth.refreshed", args[0])
			return printOne(app, e, cmd.Context(), args[0], "renewed")
		},
	}
}

func newOAuthPruneCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "prune",
		Short: "Delete the tokens of connections no longer in the config",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			e, err := app.oauthEnv()
			if err != nil {
				return err
			}
			defer e.close()
			sts, err := oauth.Statuses(cmd.Context(), e.cfg, e.store)
			if err != nil {
				return err
			}
			n := 0
			for _, s := range sts {
				if s.Orphan {
					if err := e.store.DeleteToken(cmd.Context(), s.Name); err != nil {
						return err
					}
					app.recordCLI(cmd.Context(), e.cfg, "oauth.deleted", s.Name+" (token of a removed connection)")
					n++
				}
			}
			_, err = fmt.Fprintf(app.Out, "%d token(s) deleted.\n", n)
			return err
		},
	}
}

// printOne shows one connection after a change.
func printOne(app *App, e *oauthEnv, ctx context.Context, name, verb string) error {
	sts, err := oauth.Statuses(ctx, e.cfg, e.store)
	if err != nil {
		return err
	}
	for _, s := range sts {
		if s.Name == name {
			exp := "no expiry given"
			if !s.ExpiresAt.IsZero() {
				exp = "valid until " + s.ExpiresAt.Local().Format(time.DateTime)
			}
			_, err = fmt.Fprintf(app.Out, "%s %s — %s.\n", name, verb, exp)
			return err
		}
	}
	return nil
}
