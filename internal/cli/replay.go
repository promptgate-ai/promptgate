// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/evals"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func newReplayCommand(app *App) *cobra.Command {
	var model, providerKey string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "replay <request-id>",
		Short: "Send a logged request again, optionally to another model",
		Long: "replay sends a request from the request log through the gateway's\n" +
			"current config again — the request as the provider got it, after\n" +
			"guardrails — and prints the new answer next to the old numbers. It\n" +
			"needs logging.bodies: true. No running gateway is needed; the request\n" +
			"is not logged again. The id is the ID column of `promptgate logs --json`.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("request id must be a number, got %q", args[0])
			}
			r, cfg, err := app.openLogWith(true)
			if err != nil {
				return err
			}
			row, reqBody, _, err := r.Get(cmd.Context(), id)
			r.Close()
			if err != nil {
				return err
			}
			if len(reqBody) == 0 {
				return errors.New("request " + args[0] + " was logged without its body — turn on logging.bodies to replay")
			}
			path, body, err := evals.Replay(row, reqBody, model)
			if err != nil {
				return err
			}
			g, err := app.startGateway(cfg, providerKey)
			if err != nil {
				return err
			}
			defer g.stop()
			c, err := g.post(path, body)
			if err != nil {
				return err
			}
			return printReplay(app, row, c, asJSON)
		},
	}
	cmd.Flags().StringVar(&model, "model", "", "send to this model instead (alias or provider:model)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	cmd.Flags().StringVar(&providerKey, "provider-key", "", "send this provider key (passthrough) when the config has no server-side key")
	return cmd
}

func printReplay(app *App, row store.Row, c call, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(app.Out).Encode(map[string]any{
			"original": map[string]any{"id": row.ID, "status": row.Status, "provider": row.Provider, "model": row.Model,
				"input_tokens": row.Input, "output_tokens": row.Output, "duration_ms": ms(row.Duration)},
			"replay": map[string]any{"status": c.Status, "provider": c.Event.Provider, "model": c.Event.Model,
				"input_tokens": c.Input, "output_tokens": c.Output, "duration_ms": ms(c.Latency), "answer": c.Answer},
		})
	}
	fmt.Fprintf(app.Out, "original  #%d  %d  %s/%s  %d→%d tok  %s\n", row.ID, row.Status, row.Provider, row.Model,
		row.Input+row.Cache, row.Output, fmtDur(row.Duration))
	fmt.Fprintf(app.Out, "replay        %d  %s/%s  %d→%d tok  %s\n\n%s\n", c.Status, c.Event.Provider, c.Event.Model,
		c.Input, c.Output, fmtDur(c.Latency), c.Answer)
	return nil
}
