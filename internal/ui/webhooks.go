// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp/control"
)

// The webhooks page reads and acts through the control tools — the same
// code the MCP control plane and the Management API run, so a delivery
// redelivered here is audited as ui:<user> like any other change.

type webhookRow struct {
	Name          string    `json:"name"`
	URL           string    `json:"url"`
	Events        []string  `json:"events"`
	State         string    `json:"state"`
	FailingSince  time.Time `json:"failing_since"`
	LastError     string    `json:"last_error"`
	Pending       int       `json:"pending"`
	Delivered24h  int       `json:"delivered_24h"`
	Failed24h     int       `json:"failed_24h"`
	LastDelivered time.Time `json:"last_delivered"`
	Last          string    `json:"-"`
}

type deliveryRow struct {
	ID         int64     `json:"id"`
	Webhook    string    `json:"webhook"`
	EventID    string    `json:"event_id"`
	EventType  string    `json:"event_type"`
	State      string    `json:"state"`
	Attempts   int       `json:"attempts"`
	Created    time.Time `json:"created"`
	NextAt     time.Time `json:"next_attempt"`
	Done       time.Time `json:"done"`
	LastStatus int       `json:"last_status"`
	LastError  string    `json:"last_error"`
	DurationMS int64     `json:"duration_ms"`
	Payload    string    `json:"payload"`
	Response   string    `json:"response"`
	When       string    `json:"-"`
}

type webhooksPage struct {
	Webhooks      []webhookRow
	Deliveries    []deliveryRow
	Hook, State   string
	Older         string
	Notice, Error string
	NoControl     bool
}

// read runs a read tool and decodes its answer into into.
func (u *UI) read(r *http.Request, s *session, tool string, q url.Values, into any) error {
	if u.opts.Control == nil {
		return errors.New("the control tools aren't available")
	}
	v, err := u.opts.Control.Read(r.Context(), u.caller(r, s), tool, q)
	if err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

func (u *UI) caller(r *http.Request, s *session) control.Caller {
	return control.Caller{Key: s.user, IP: u.clientIP(r), Via: "ui"}
}

func (u *UI) webhooks(w http.ResponseWriter, r *http.Request, s *session) {
	q := r.URL.Query()
	p := webhooksPage{Hook: q.Get("webhook"), State: q.Get("state"), NoControl: u.opts.Control == nil}
	var hooks struct{ Webhooks []webhookRow }
	if err := u.read(r, s, "webhooks", nil, &hooks); err != nil && !p.NoControl {
		p.Error = err.Error()
	}
	now := u.now()
	for _, h := range hooks.Webhooks {
		h.Last = "never"
		if !h.LastDelivered.IsZero() {
			h.Last = since(h.LastDelivered, now)
		}
		p.Webhooks = append(p.Webhooks, h)
	}
	f := url.Values{"limit": {"50"}}
	for _, k := range []string{"webhook", "state", "before"} {
		if v := q.Get(k); v != "" {
			f.Set(k, v)
		}
	}
	var list struct {
		Deliveries []deliveryRow
		NextBefore int64 `json:"next_before"`
	}
	if len(p.Webhooks) > 0 {
		if err := u.read(r, s, "webhook_deliveries", f, &list); err != nil {
			p.Error = err.Error()
		}
	}
	for _, d := range list.Deliveries {
		d.When = since(d.Created, now)
		p.Deliveries = append(p.Deliveries, d)
	}
	if list.NextBefore > 0 {
		f.Set("before", strconv.FormatInt(list.NextBefore, 10))
		f.Del("limit")
		p.Older = u.opts.Mount + "/webhooks?" + f.Encode()
	}
	switch q.Get("done") {
	case "redelivered":
		p.Notice = "Queued again — the gateway sends them within seconds."
	case "none":
		p.Notice = "Nothing to queue: only finished deliveries go out again."
	}
	if t := q.Get("tested"); t != "" {
		p.Notice = t
	}
	if msg := q.Get("error"); msg != "" {
		p.Error = msg
	}
	u.render(w, r, s, http.StatusOK, "webhooks", page{Title: "Webhooks", Active: "webhooks", Data: p})
}

func (u *UI) webhookDelivery(w http.ResponseWriter, r *http.Request, s *session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		u.notFound(w, r, s)
		return
	}
	var one struct{ Delivery deliveryRow }
	if err := u.read(r, s, "webhook_deliveries", url.Values{"id": {strconv.FormatInt(id, 10)}}, &one); err != nil {
		if errors.Is(err, control.ErrNotFound) {
			u.notFound(w, r, s)
			return
		}
		u.fail(w, "webhook delivery", err)
		return
	}
	d := one.Delivery
	d.When = since(d.Created, u.now())
	d.Payload = pretty([]byte(d.Payload))
	u.render(w, r, s, http.StatusOK, "webhook_delivery", page{Title: fmt.Sprintf("Delivery %d", id), Active: "webhooks", Data: d})
}

// webhookAction: test a webhook, or queue its failed deliveries again,
// or one delivery (name "delivery", the id in the form).
func (u *UI) webhookAction(w http.ResponseWriter, r *http.Request, s *session) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if u.opts.Control == nil {
		u.redirect(w, r, "/webhooks?error="+urlEscape("the control tools aren't available"))
		return
	}
	var tool string
	var args map[string]any
	switch {
	case action == "test":
		tool, args = "webhook_test", map[string]any{"name": name}
	case action == "redeliver" && name == "delivery":
		id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
		tool, args = "webhook_redeliver", map[string]any{"ids": []int64{id}}
	case action == "redeliver":
		tool, args = "webhook_redeliver", map[string]any{"failed_of": name}
	default:
		u.notFound(w, r, s)
		return
	}
	raw, _ := json.Marshal(args)
	v, err := u.opts.Control.Act(r.Context(), u.caller(r, s), tool, raw)
	if err != nil {
		u.redirect(w, r, "/webhooks?error="+urlEscape(err.Error()))
		return
	}
	res, _ := v.(map[string]any)
	if tool == "webhook_test" {
		msg := fmt.Sprintf("%s answered HTTP %v in %v ms.", name, res["status"], res["took_ms"])
		if e, _ := res["error"].(string); e != "" {
			msg = fmt.Sprintf("%s didn't accept the test event: %s", name, e)
		}
		u.redirect(w, r, "/webhooks?tested="+urlEscape(msg))
		return
	}
	if n, _ := res["queued"].(int64); n == 0 {
		u.redirect(w, r, "/webhooks?done=none")
		return
	}
	u.redirect(w, r, "/webhooks?done=redelivered")
}
