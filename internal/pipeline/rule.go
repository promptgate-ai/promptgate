// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/json"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// applyRoute applies the first of the endpoint's routes whose conditions
// hold: another model, params over the endpoint's. It runs before the
// provider is resolved, so budgets, limits and fallbacks follow the
// model the route picked.
func applyRoute(h *Engine, x *exchange) *rejection {
	ep := x.ep
	if ep == nil || len(ep.Rules) == 0 {
		return nil
	}
	r := ep.Route(endpoint.RouteInput{
		Now: x.start, Stream: x.ev.Stream, Key: x.ev.Key, User: x.user.ID, Values: x.vals,
		InputTokens: func() int { return x.inputTokens() },
		Messages:    func() int { return x.messageCount() },
		SpendPct:    func() (float64, bool) { return h.spendPct(x) },
	})
	if r == nil {
		return nil
	}
	x.ev.Ext().Rule = r.Name
	body := x.body
	var err error
	if r.Model != "" {
		model, _ := json.Marshal(r.Model)
		body, err = jsonsniff.Set(body, "model", model)
	}
	for _, p := range r.Params {
		if err == nil {
			body, err = jsonsniff.Set(body, p.Key, p.Raw)
		}
	}
	if err == nil {
		err = jsonsniff.FindInto(body, x.fields[:], sniffKeys...)
	}
	if err != nil {
		return reject(http.StatusInternalServerError, "route "+r.Name+": "+err.Error())
	}
	x.body = body
	x.ev.Model, _ = x.fields[0].String(x.body)
	return nil
}

// inputTokens estimates the prompt as characters / 4 over the messages
// and the system prompt.
func (x *exchange) inputTokens() int {
	f, err := jsonsniff.Find(x.body, "messages", "system")
	if err != nil {
		return 0
	}
	return ((f[0].End - f[0].Start) + (f[1].End - f[1].Start)) / 4
}

func (x *exchange) messageCount() int {
	f, err := jsonsniff.Find(x.body, "messages")
	if err != nil || !f[0].Found {
		return 0
	}
	var list []json.RawMessage
	if json.Unmarshal(f[0].Raw(x.body), &list) != nil {
		return 0
	}
	return len(list)
}

// spendPct is the endpoint's spend this month as a share of its monthly
// budget (USD, else tokens).
func (h *Engine) spendPct(x *exchange) (float64, bool) {
	b, ok := x.snap.Budgets.Endpoints.For(x.ep.Slug)
	if !ok || h.budgets == nil {
		return 0, false
	}
	s := h.budgets.Spent(budget.ScopeEndpoint, x.ep.Slug, x.start)
	switch {
	case b.MonthlyUSD > 0:
		return 100 * s.MonthUSD / b.MonthlyUSD, true
	case b.MonthlyTokens > 0:
		return 100 * float64(s.MonthTokens) / float64(b.MonthlyTokens), true
	}
	return 0, false
}
