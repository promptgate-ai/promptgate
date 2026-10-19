// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/budget"
)

// Option configures a Handler.
type Option func(*Handler)

// WithBudgets enforces the snapshot's budgets with t's counters.
func WithBudgets(t *budget.Tracker) Option { return func(h *Handler) { h.budgets = t } }

// checkBudget refuses requests whose total, key or user budget is used
// up, with
// 402: retrying won't help until the period resets, and SDKs retry 429
// automatically. Provider budgets are checked per candidate in admit, so
// a fallback can take over from a provider that is out of budget.
func checkBudget(h *Handler, x *exchange) *rejection {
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
