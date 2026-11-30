// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// jsonDetail is one request with its content, for logs show --json.
type jsonDetail struct {
	jsonRow
	Request  string `json:"request,omitempty"`
	Response string `json:"response,omitempty"`
	Content  string `json:"content"` // shown, not_logged or sealed
}

func newLogsShowCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: "Show one request with what the provider got and answered",
		Long: "show prints one logged request — the id is the # column of promptgate logs —\n" +
			"and, with logging.bodies on, the request as the provider got it (after\n" +
			"guardrails) and its answer, decrypted with the secret key.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("request id must be a number, got %q", args[0])
			}
			r, _, err := app.openLogWith(true)
			if err != nil {
				return err
			}
			defer r.Close()
			row, req, resp, err := r.Get(cmd.Context(), id)
			content := "shown"
			switch {
			case errors.Is(err, store.ErrSealed):
				content = "sealed"
			case err != nil:
				return err
			case req == nil && resp == nil:
				content = "not_logged"
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(jsonDetail{jsonOf(row), string(req), string(resp), content})
			}
			if err := printRows(app.Out, []store.Row{row}, false); err != nil {
				return err
			}
			switch content {
			case "sealed":
				fmt.Fprintf(app.Out, "\n%v.\n", err)
			case "not_logged":
				fmt.Fprintln(app.Out, "\nLogged without its content — set logging.bodies: true to keep it.")
			default:
				fmt.Fprintf(app.Out, "\nSent to the provider:\n%s\n\nAnswer:\n%s\n", indented(req), indented(resp))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print it as one JSON object")
	return cmd
}

// indented pretty-prints JSON and leaves anything else (event streams)
// as it is.
func indented(b []byte) string {
	if len(b) == 0 {
		return "(none)"
	}
	var out bytes.Buffer
	if json.Valid(b) && json.Indent(&out, b, "", "  ") == nil {
		return out.String()
	}
	return string(b)
}
