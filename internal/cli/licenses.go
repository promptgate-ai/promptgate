// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/notices"
)

func newLicensesCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "licenses",
		Short: "Show the licenses of third-party software and data in this binary",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			_, err := io.WriteString(app.Out, notices.Text)
			return err
		},
	}
}
