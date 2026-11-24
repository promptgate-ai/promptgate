// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"errors"
	"fmt"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"
)

func newUninstallCommand(app *App) *cobra.Command {
	var system bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop and remove the PromptGate service",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			m, err := app.manager(serviceSpec{system: system})
			if err != nil {
				return err
			}
			_ = m.Stop() // may already be stopped
			if err := m.Uninstall(); err != nil {
				return fmt.Errorf("uninstall service: %w", err)
			}
			fmt.Fprintln(app.Out, "PromptGate service removed. Config, keys and request log are kept.")
			return app.offerDisconnect()
		},
	}
	cmd.Flags().BoolVar(&system, "system", false, "remove the system-wide service")
	return cmd
}

func newServiceCommand(app *App) *cobra.Command {
	var system bool
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Control the installed PromptGate service",
	}
	cmd.PersistentFlags().BoolVar(&system, "system", false, "act on the system-wide service")
	action := func(use, short, done string, do func(Manager) error) *cobra.Command {
		return &cobra.Command{
			Use: use, Short: short, Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				m, err := app.manager(serviceSpec{system: system})
				if err != nil {
					return err
				}
				if err := do(m); err != nil {
					return fmt.Errorf("%s service: %w", use, err)
				}
				_, err = fmt.Fprintln(app.Out, done)
				return err
			},
		}
	}
	cmd.AddCommand(
		action("start", "Start the service", "PromptGate service started.", Manager.Start),
		action("stop", "Stop the service", "PromptGate service stopped.", Manager.Stop),
		action("restart", "Restart the service (e.g. after `promptgate update`)", "PromptGate service restarted.", Manager.Restart),
		&cobra.Command{
			Use: "status", Short: "Show whether the service is installed and running", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				m, err := app.manager(serviceSpec{system: system})
				if err != nil {
					return err
				}
				st, err := m.Status()
				switch {
				case errors.Is(err, service.ErrNotInstalled):
					_, err = fmt.Fprintln(app.Out, "not installed — run `promptgate install`")
					return err
				case err != nil:
					return err
				}
				_, err = fmt.Fprintln(app.Out, statusText(st))
				return err
			},
		},
	)
	return cmd
}

func statusText(st service.Status) string {
	switch st {
	case service.StatusRunning:
		return "running"
	case service.StatusStopped:
		return "stopped — start it with `promptgate service start`"
	default:
		return "unknown"
	}
}
