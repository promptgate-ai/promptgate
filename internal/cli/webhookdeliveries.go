// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// deliveryJSON is a delivery as --json prints it.
type deliveryJSON struct {
	ID         int64           `json:"id"`
	Webhook    string          `json:"webhook"`
	EventID    string          `json:"event_id"`
	EventType  string          `json:"event_type"`
	State      string          `json:"state"`
	Attempts   int             `json:"attempts"`
	Created    time.Time       `json:"created"`
	NextAt     time.Time       `json:"next_attempt,omitzero"`
	DoneAt     time.Time       `json:"done,omitzero"`
	LastStatus int             `json:"last_status,omitempty"`
	LastError  string          `json:"last_error,omitempty"`
	Response   string          `json:"response,omitempty"`
	DurationMS int64           `json:"duration_ms"`
	Payload    json.RawMessage `json:"payload,omitempty"` // with --id only
}

func deliveryOf(d store.Delivery, payload bool) deliveryJSON {
	out := deliveryJSON{ID: d.ID, Webhook: d.Hook, EventID: d.EventID, EventType: d.EventType, State: d.State,
		Attempts: d.Attempts, Created: d.Created, DoneAt: d.DoneAt, LastStatus: d.LastStatus, LastError: d.LastError,
		Response: d.Response, DurationMS: d.Duration.Milliseconds()}
	if d.State == store.DeliveryPending {
		out.NextAt = d.NextAt
	}
	if payload && json.Valid(d.Payload) {
		out.Payload = d.Payload
	}
	return out
}

func newWebhooksDeliveriesCommand(app *App) *cobra.Command {
	var f store.DeliveryFilter
	var id int64
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "deliveries [webhook]",
		Short: "Deliveries, newest first: state, attempts, last answer",
		Long: "Deliveries are kept 30 days after they finish. --id shows one with the\n" +
			"event it carries and the receiver's answer (its first 2 KB).",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			st, err := app.openWebhookStore(l.cfg)
			if errors.Is(err, fs.ErrNotExist) {
				_, err = fmt.Fprintln(app.Out, "No deliveries yet.")
				return err
			} else if err != nil {
				return err
			}
			defer st.Close()
			if id > 0 {
				d, err := st.Delivery(cmd.Context(), id)
				if err != nil {
					return err
				}
				return app.printDelivery(deliveryOf(d, true), asJSON)
			}
			if len(args) == 1 {
				f.Hook = args[0]
			}
			if f.State != "" && !slices.Contains([]string{store.DeliveryPending, store.DeliveryDelivered, store.DeliveryFailed}, f.State) {
				return fmt.Errorf("--state %s: use pending, delivered or failed", f.State)
			}
			ds, err := st.Deliveries(cmd.Context(), f)
			if err != nil {
				return err
			}
			if asJSON {
				out := make([]deliveryJSON, len(ds))
				for i, d := range ds {
					out[i] = deliveryOf(d, false)
				}
				return json.NewEncoder(app.Out).Encode(out)
			}
			if len(ds) == 0 {
				_, err := fmt.Fprintln(app.Out, "No deliveries match.")
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tCREATED\tWEBHOOK\tEVENT\tSTATE\tATTEMPTS\tLAST")
			for _, d := range ds {
				last := d.LastError
				if last == "" && d.LastStatus > 0 {
					last = "HTTP " + strconv.Itoa(d.LastStatus)
				}
				if d.State == store.DeliveryPending && d.Attempts > 0 {
					last += ", next " + d.NextAt.Local().Format("15:04:05")
				}
				fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%d\t%s\n", d.ID, d.Created.Local().Format("2006-01-02 15:04:05"),
					d.Hook, d.EventType, d.State, d.Attempts, last)
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&f.State, "state", "", "only pending, delivered or failed deliveries")
	cmd.Flags().IntVarP(&f.Limit, "limit", "n", 50, "how many")
	cmd.Flags().Int64Var(&f.BeforeID, "before", 0, "only deliveries older than this id (paging)")
	cmd.Flags().Int64Var(&id, "id", 0, "show one delivery in full")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func (a *App) printDelivery(d deliveryJSON, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(a.Out).Encode(d)
	}
	w := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "id\t%d\nwebhook\t%s\nevent\t%s (%s)\nstate\t%s\nattempts\t%d\ncreated\t%s\n",
		d.ID, d.Webhook, d.EventType, d.EventID, d.State, d.Attempts, localTime(d.Created))
	if !d.NextAt.IsZero() {
		fmt.Fprintf(w, "next attempt\t%s\n", d.NextAt.Local().Format("2006-01-02 15:04:05"))
	}
	if !d.DoneAt.IsZero() {
		fmt.Fprintf(w, "finished\t%s\n", d.DoneAt.Local().Format("2006-01-02 15:04:05"))
	}
	if d.LastStatus > 0 || d.LastError != "" {
		fmt.Fprintf(w, "last attempt\tHTTP %d in %d ms %s\n", d.LastStatus, d.DurationMS, d.LastError)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, d.Payload, "", "  ") == nil {
		fmt.Fprintf(a.Out, "\npayload:\n%s\n", pretty.String())
	}
	if d.Response != "" {
		fmt.Fprintf(a.Out, "\nanswer:\n%s\n", d.Response)
	}
	return nil
}

func newWebhooksRedeliverCommand(app *App) *cobra.Command {
	var failedOf string
	cmd := &cobra.Command{
		Use:   "redeliver <id>... | --failed <webhook>",
		Short: "Queue finished deliveries again, attempts reset",
		Long: "redeliver puts deliveries back into the queue: the ids given, or every\n" +
			"delivery a webhook gave up with --failed. They go out before the webhook's\n" +
			"newer events; the running gateway picks them up within seconds.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if (failedOf == "") == (len(args) == 0) {
				return errors.New("give delivery ids or --failed <webhook>")
			}
			var ids []int64
			for _, a := range args {
				id, err := strconv.ParseInt(a, 10, 64)
				if err != nil || id <= 0 {
					return fmt.Errorf("%q is not a delivery id", a)
				}
				ids = append(ids, id)
			}
			l, err := app.load()
			if err != nil {
				return err
			}
			if _, ok := l.cfg.Webhooks[failedOf]; failedOf != "" && !ok {
				return fmt.Errorf("no webhook %q", failedOf)
			}
			st, err := app.openWebhookStore(l.cfg)
			if err != nil {
				return err
			}
			defer st.Close()
			n, err := st.Redeliver(cmd.Context(), failedOf, ids, time.Now())
			if err != nil {
				return err
			}
			if n > 0 {
				detail := fmt.Sprintf("%d deliveries %v", n, args)
				if failedOf != "" {
					detail = fmt.Sprintf("%d failed deliveries of %s", n, failedOf)
				}
				app.recordCLI(cmd.Context(), l.cfg, "webhook.redelivered", detail)
			}
			_, err = fmt.Fprintf(app.Out, "Queued %d deliveries again; the running gateway sends them within seconds.\n", n)
			return err
		},
	}
	cmd.Flags().StringVar(&failedOf, "failed", "", "every delivery this webhook gave up")
	return cmd
}
