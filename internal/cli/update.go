// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/update"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// EnvUpdateURL points the updater at another manifest (mirrors, tests).
const EnvUpdateURL = "PROMPTGATE_UPDATE_URL"

func newUpdateCommand(app *App) *cobra.Command {
	var checkOnly, force bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update promptgate to the latest release",
		Long: "update downloads the latest release, verifies its Ed25519 signature and\n" +
			"SHA-256 checksum, and replaces this binary. Installs managed by Homebrew\n" +
			"or a system package manager must be updated there.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			app.banner()
			pub, err := update.ReleaseKey()
			if err != nil {
				return err
			}
			url := app.Getenv(EnvUpdateURL)
			if url == "" {
				url = update.DefaultManifestURL
			}
			u := update.NewUpdater(url, version.Version, runtime.GOOS, runtime.GOARCH, pub)
			m, newer, err := u.Check(cmd.Context())
			if err != nil {
				return err
			}
			switch {
			case !newer && !force:
				_, err := fmt.Fprintf(app.Out, "promptgate %s is up to date (latest: %s).\n", version.Version, m.Version)
				return err
			case checkOnly:
				_, err := fmt.Fprintf(app.Out, "Update available: %s → %s (released %s)\nRun `promptgate update` to install it.\n",
					version.Version, m.Version, m.ReleasedAt.Format("2006-01-02"))
				return err
			}
			exe, err := app.executable()
			if err != nil {
				return err
			}
			if by := update.ManagedBy(exe); by != "" && !force {
				return fmt.Errorf("%s is managed by %s", exe, by)
			}
			bin, err := u.Download(cmd.Context(), m)
			if err != nil {
				return err
			}
			if err := update.Replace(exe, bin, runtime.GOOS); err != nil {
				return err
			}
			_, err = fmt.Fprintf(app.Out, "Updated promptgate %s → %s (signature and checksum verified).\n"+
				"Restart a running gateway to use it: promptgate service restart\n", version.Version, m.Version)
			return err
		},
	}
	cmd.Flags().BoolVar(&checkOnly, "check", false, "only report whether an update is available")
	cmd.Flags().BoolVar(&force, "force", false, "reinstall even when up to date or package-managed")
	return cmd
}

// executable resolves the running binary through symlinks; tests
// override it via App.Executable.
func (a *App) executable() (string, error) {
	if a.Executable != nil {
		return a.Executable()
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}
