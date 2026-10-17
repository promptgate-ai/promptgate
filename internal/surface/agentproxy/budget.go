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

// checkBudget refuses requests whose total, key or provider budget is
// used up, with 402: retrying won't help until the period resets, and
// SDKs retry 429 automatically.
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
	p := x.sel.provider.Name
	if b, ok := bs.Providers.For(p); ok {
		if over := h.budgets.Check(budget.ScopeProvider, p, b, x.start); over != nil {
			return overBudget("provider "+p, over)
		}
	}
	return nil
}

func overBudget(what string, over *budget.Exceeded) *rejection {
	return reject(http.StatusPaymentRequired, "budget exceeded for "+what+": "+over.String())
}
