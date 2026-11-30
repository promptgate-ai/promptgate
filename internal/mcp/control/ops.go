// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/lists"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/webhook"
)

const maxOpsRows = 100

func init() {
	for _, n := range []string{"webhooks", "webhook_deliveries", "audit", "webhook_redeliver"} {
		logTools[n] = true // the queue and the trail live in the request log
	}
	register(tool{name: "webhooks", desc: "The webhooks: URL (credentials removed), events, state (ok, idle, failing, disabled), queue and deliveries in the last 24 hours.",
		schema: `{"type":"object","properties":{}}`, run: webhooksView})
	register(tool{name: "webhook_deliveries", desc: "Webhook deliveries, newest first: state, attempts, last answer. With id: one delivery with the event it carries.",
		schema: `{"type":"object","properties":{"webhook":{"type":"string"},"state":{"type":"string","enum":["pending","delivered","failed"]},` +
			`"limit":{"type":"integer","minimum":1,"maximum":100},"before":{"type":"integer","description":"only older deliveries: next_before of the previous page"},` +
			`"id":{"type":"integer","description":"one delivery, with its payload"}}}`,
		run: deliveriesView})
	register(tool{name: "audit", desc: "The audit trail, newest first: every change and sign-in, who made it and from where.",
		schema: `{"type":"object","properties":{"since":{"type":"string","description":"e.g. 24h, 7d"},` +
			`"actor":{"type":"string","description":"ui:<user>, cli, mcp:<key>, api:<key>, gateway"},` +
			`"action":{"type":"string","description":"an action like key.created, or a prefix: key.*"},` +
			`"limit":{"type":"integer","minimum":1,"maximum":100},"before":{"type":"integer","description":"next_before of the previous page"}}}`,
		run: auditView})
	register(tool{name: "webhook_test", write: true, desc: "Send a signed webhook.test event to a webhook now, outside the queue, and return its answer.",
		schema: `{"type":"object","required":["name"],"properties":{"name":{"type":"string"}}}`, run: webhookTest})
	register(tool{name: "webhook_redeliver", write: true, desc: "Queue finished deliveries again, attempts reset: the ids given, or every failed one of a webhook.",
		schema: `{"type":"object","properties":{"ids":{"type":"array","items":{"type":"integer"}},"failed_of":{"type":"string","description":"a webhook: all its failed deliveries"}}}`,
		run:    webhookRedeliver})
}

func (c *Control) webhookStore() (*store.WebhookStore, error) { return store.OpenWebhooks(c.o.LogPath) }

func webhooksView(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return nil, err
	}
	cfg := c.o.Snapshot().Config
	st, err := c.webhookStore()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	states, err := st.HookStates(ctx, c.o.Now().Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	type row struct {
		Name          string    `json:"name"`
		URL           string    `json:"url"`
		Events        []string  `json:"events"`
		State         string    `json:"state"`
		FailingSince  time.Time `json:"failing_since,omitzero"`
		LastError     string    `json:"last_error,omitzero"`
		Pending       int       `json:"pending"`
		Delivered24h  int       `json:"delivered_24h"`
		Failed24h     int       `json:"failed_24h"`
		LastDelivered time.Time `json:"last_delivered,omitzero"`
	}
	out := []row{}
	for _, name := range slices.Sorted(maps.Keys(cfg.Webhooks)) {
		h, s := cfg.Webhooks[name], states[name]
		r := row{Name: name, URL: lists.Redact(h.URL), Events: h.Events, State: "ok", Pending: s.Pending,
			Delivered24h: s.Delivered, Failed24h: s.Failed, LastDelivered: s.LastDelivered}
		switch {
		case h.Disabled:
			r.State = "disabled"
		case s.Failing:
			r.State, r.FailingSince, r.LastError = "failing", s.Since, s.LastError
		case s.LastDelivered.IsZero() && s.Pending == 0:
			r.State = "idle"
		}
		out = append(out, r)
	}
	return map[string]any{"webhooks": out}, nil
}

func deliveriesView(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	var a struct {
		Webhook, State string
		Limit          int
		Before, ID     int64
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	st, err := c.webhookStore()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	if a.ID > 0 {
		d, err := st.Delivery(ctx, a.ID)
		if err != nil {
			return nil, notFound{fmt.Errorf("no delivery %d", a.ID)}
		}
		return map[string]any{"delivery": delivery(d, true)}, nil
	}
	if a.Limit <= 0 {
		a.Limit = 50
	}
	a.Limit = min(a.Limit, maxOpsRows)
	ds, err := st.Deliveries(ctx, store.DeliveryFilter{Hook: a.Webhook, State: a.State, BeforeID: a.Before, Limit: a.Limit})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(ds))
	for _, d := range ds {
		out = append(out, delivery(d, false))
	}
	page := map[string]any{"deliveries": out}
	if len(ds) == a.Limit {
		page["next_before"] = ds[len(ds)-1].ID
	}
	return page, nil
}

func delivery(d store.Delivery, payload bool) map[string]any {
	m := map[string]any{"id": d.ID, "webhook": d.Hook, "event_id": d.EventID, "event_type": d.EventType, "state": d.State,
		"attempts": d.Attempts, "created": d.Created, "last_status": d.LastStatus, "last_error": d.LastError,
		"duration_ms": d.Duration.Milliseconds()}
	if d.State == store.DeliveryPending {
		m["next_attempt"] = d.NextAt
	}
	if !d.DoneAt.IsZero() {
		m["done"] = d.DoneAt
	}
	if payload {
		m["payload"], m["response"] = string(d.Payload), d.Response
	}
	return m
}

func auditView(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	var a struct {
		Since, Actor, Action string
		Limit                int
		Before               int64
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	f := store.AuditFilter{Actor: a.Actor, Action: a.Action, BeforeSeq: a.Before}
	if a.Since != "" {
		from, err := since(a.Since, 0, c.o.Now())
		if err != nil {
			return nil, err
		}
		f.Since = from
	}
	if a.Limit <= 0 {
		a.Limit = 50
	}
	a.Limit = min(a.Limit, maxOpsRows)
	st, err := store.OpenAudit(c.o.LogPath)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	rows, err := st.AuditPage(ctx, f, a.Limit)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{"seq": r.Seq, "time": r.Time, "actor": r.Actor, "action": r.Action,
			"detail": r.Detail, "ip": r.IP})
	}
	page := map[string]any{"entries": out}
	if len(rows) == a.Limit {
		page["next_before"] = rows[len(rows)-1].Seq
	}
	return page, nil
}

func webhookTest(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct{ Name string }
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if _, ok := c.o.Snapshot().Config.Webhooks[a.Name]; !ok {
		return nil, notFound{fmt.Errorf("no webhook named %q", a.Name)}
	}
	res, err := webhook.Test(ctx, c.o.Snapshot().Config, a.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": a.Name, "delivered": res.Error == "", "status": res.Status, "error": res.Error,
		"response": res.Response, "event_id": res.EventID, "took_ms": res.Took.Milliseconds()}, nil
}

func webhookRedeliver(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct {
		IDs      []int64
		FailedOf string `json:"failed_of"`
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if len(a.IDs) == 0 == (a.FailedOf == "") {
		return nil, argError{errors.New("give ids or failed_of, not both")}
	}
	if a.FailedOf != "" {
		if _, ok := c.o.Snapshot().Config.Webhooks[a.FailedOf]; !ok {
			return nil, notFound{fmt.Errorf("no webhook named %q", a.FailedOf)}
		}
	}
	st, err := c.webhookStore()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	n, err := st.Redeliver(ctx, a.FailedOf, a.IDs, c.o.Now())
	if err != nil {
		return nil, err
	}
	if n > 0 {
		detail := fmt.Sprintf("%d deliveries", n)
		if a.FailedOf != "" {
			detail = fmt.Sprintf("%d failed deliveries of %s", n, a.FailedOf)
		}
		if err := c.o.Audit(ctx, audit.Entry{Time: c.o.Now(), Actor: who.actor(), Action: "webhook.redelivered", Detail: detail, IP: who.IP}); err != nil {
			return nil, saved{fmt.Errorf("queued, but the audit trail failed: %v", err)}
		}
	}
	return map[string]any{"queued": n}, nil
}
