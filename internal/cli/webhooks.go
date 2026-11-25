// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/lists"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/webhook"
)

func newWebhooksCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "webhooks",
		Short: "Inspect, test and redeliver webhooks",
		Long: "Webhooks send events to your own URLs (webhooks: in the config). The running\n" +
			"gateway queues and delivers them; these commands read that queue.",
	}
	cmd.AddCommand(newWebhooksListCommand(app), newWebhooksTestCommand(app),
		newWebhooksDeliveriesCommand(app), newWebhooksRedeliverCommand(app))
	return cmd
}

// webhookRow is one configured webhook with its queue.
type webhookRow struct {
	Name          string    `json:"name"`
	URL           string    `json:"url"` // without query and credentials
	Events        []string  `json:"events"`
	State         string    `json:"state"` // ok, failing, disabled, idle
	Pending       int       `json:"pending"`
	Delivered24h  int       `json:"delivered_24h"`
	Failed24h     int       `json:"failed_24h"`
	LastDelivered time.Time `json:"last_delivered,omitzero"`
	FailingSince  time.Time `json:"failing_since,omitzero"`
	LastError     string    `json:"last_error,omitempty"`
}

func newWebhooksListCommand(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Configured webhooks: state, queue, deliveries in the last 24 h",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			states := map[string]store.HookState{}
			if st, err := app.openWebhookStore(l.cfg); err == nil {
				defer st.Close()
				if states, err = st.HookStates(cmd.Context(), time.Now().Add(-24*time.Hour)); err != nil {
					return err
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			var rows []webhookRow
			for _, name := range slices.Sorted(maps.Keys(l.cfg.Webhooks)) {
				rows = append(rows, webhookRowOf(name, l.cfg.Webhooks[name], states[name]))
			}
			if asJSON {
				if rows == nil {
					rows = []webhookRow{}
				}
				return json.NewEncoder(app.Out).Encode(rows)
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintln(app.Out, "No webhooks configured (webhooks: in the config).")
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tURL\tEVENTS\tSTATE\tPENDING\tDELIVERED 24H\tFAILED 24H\tLAST DELIVERY")
			for _, r := range rows {
				state := r.State
				if r.State == "failing" {
					state = fmt.Sprintf("failing since %s: %s", r.FailingSince.Local().Format("01-02 15:04"), r.LastError)
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%d\t%d\t%s\n", r.Name, r.URL, strings.Join(r.Events, ","), state,
					r.Pending, r.Delivered24h, r.Failed24h, localTime(r.LastDelivered))
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func webhookRowOf(name string, h config.Webhook, st store.HookState) webhookRow {
	r := webhookRow{Name: name, URL: lists.Redact(h.URL), Events: h.Events, Pending: st.Pending,
		Delivered24h: st.Delivered, Failed24h: st.Failed, LastDelivered: st.LastDelivered}
	switch {
	case h.Disabled:
		r.State = "disabled"
	case st.Failing:
		r.State, r.FailingSince, r.LastError = "failing", st.Since, st.LastError
	case st.LastDelivered.IsZero() && st.Pending == 0:
		r.State = "idle"
	default:
		r.State = "ok"
	}
	return r
}

func newWebhooksTestCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "test <webhook>",
		Short: "Send a signed webhook.test event to a webhook now and show the answer",
		Long: "test posts one webhook.test event to the webhook the way deliveries go —\n" +
			"signed, with its headers, timeout and SSRF check — but directly, not through\n" +
			"the queue, whatever events the webhook takes. Exit code 1 unless it answered 2xx.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			res, err := webhook.Test(cmd.Context(), l.cfg, args[0])
			if err != nil {
				return err
			}
			if res.Error != "" {
				fmt.Fprintf(app.Out, "%s: failed after %s — %s\n", args[0], fmtDur(res.Took), res.Error)
			} else {
				fmt.Fprintf(app.Out, "%s: delivered in %s — HTTP %d (event %s)\n", args[0], fmtDur(res.Took), res.Status, res.EventID)
			}
			if res.Response != "" {
				fmt.Fprintf(app.Out, "answer: %s\n", res.Response)
			}
			if res.Error != "" {
				return fmt.Errorf("%s did not accept the test delivery", args[0])
			}
			return nil
		},
	}
}

// openWebhookStore opens the delivery queue in the request log;
// fs.ErrNotExist when there is no log yet.
func (a *App) openWebhookStore(cfg *config.Config) (*store.WebhookStore, error) {
	path, err := a.logPath(cfg)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, errors.New("webhooks need the request log, and logging.store is off")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	return store.OpenWebhooks(path)
}

// localTime shows a time as local date and minute; "-" for none.
func localTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}
