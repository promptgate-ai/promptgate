// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/ops"
)

// Option configures an Engine.
type Option func(*Engine)

// WithBudgets enforces the snapshot's budgets with t's counters.
func WithBudgets(t *budget.Tracker) Option { return func(h *Engine) { h.budgets = t } }

// WithEvents reports rate limit refusals on b.
func WithEvents(b *ops.Bus) Option { return func(h *Engine) { h.limiter.OnDeny(b.LimitDenied()) } }

// checkBudget refuses requests whose total, key, endpoint or user budget
// is used up, with 402: retrying won't help until the period resets, and SDKs retry 429
// automatically. Provider budgets are checked per candidate in admit, so
// a fallback can take over from a provider that is out of budget.
func checkBudget(h *Engine, x *exchange) *rejection {
	bs := &x.snap.Budgets
	if bs.Empty || h.budgets == nil {
		return nil
	}
	if !bs.Total.IsZero() {
		if over := h.budgets.Check(budget.ScopeTotal, "", bs.Total, x.start); over != nil {
			return overBudget("total", over)
		}
	}
	if m := x.dec.Managed; m != nil {
		if b, ok := bs.Keys.For(m.Name); ok {
			if over := h.budgets.Check(budget.ScopeKey, m.Name, b, x.start); over != nil {
				return overBudget("key "+m.Name, over)
			}
		}
	}
	if ep := x.endpointSlug(); ep != "" {
		if b, ok := bs.Endpoints.For(ep); ok {
			if over := h.budgets.Check(budget.ScopeEndpoint, ep, b, x.start); over != nil {
				return overBudget("endpoint "+ep, over)
			}
		}
	}
	if u := x.user.ID; u != "" {
		// Looked up by the id sent, counted under the id as logged. The
		// refusal names no id: it is logged too.
		if b, ok := bs.Users.For(u); ok {
			if over := h.budgets.Check(budget.ScopeUser, budget.UserName(x.ev.Key, x.ev.User), b, x.start); over != nil {
				return overBudget("this user", over)
			}
		}
	}
	return nil
}

func overBudget(what string, over *budget.Exceeded) *rejection {
	return reject(http.StatusPaymentRequired, "budget exceeded for "+what+": "+over.String())
}
