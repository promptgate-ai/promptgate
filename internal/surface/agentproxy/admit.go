// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// admit keeps the candidates this caller may use: the provider speaks the
// route's format, the key may use it, a credential exists for it, and its
// budget isn't used up. Without any left, the primary's reason is the
// answer — so a request without fallbacks fails exactly as it always did.
func admit(h *Handler, x *exchange) *rejection {
	var first *rejection
	primary := x.cands[0].provider // read before kept overwrites x.cands
	kept := x.cands[:0]
	for i, c := range x.cands {
		if rej := h.admitOne(x, &c, primary); rej != nil {
			if first == nil {
				first = rej
			}
			if i > 0 { // explain unused fallbacks if the request fails
				x.unusable = append(x.unusable, rej.msg)
			}
			continue
		}
		kept = append(kept, c)
	}
	x.cands = kept
	if len(kept) == 0 {
		return first
	}
	return nil
}

func (h *Handler) admitOne(x *exchange, c *selection, primary *catalog.Provider) *rejection {
	p := c.provider
	if !compatible(x.rt.family, p) {
		return reject(http.StatusBadRequest, "provider "+p.Name+
			" does not speak the Anthropic Messages API; cross-format translation is not available yet")
	}
	c.apiKey = x.dec.PassKey
	if m := x.dec.Managed; m != nil {
		if !m.Allows(p.Name) {
			return reject(http.StatusForbidden, "key "+m.Name+" may not use provider "+p.Name)
		}
		if !p.HasServerKey() {
			return reject(http.StatusServiceUnavailable, "provider "+p.Name+" has no server-side API key configured")
		}
		c.apiKey = p.APIKey
	} else if p != primary && p.Auth != catalog.AuthNone {
		// A passthrough key belongs to the primary's provider; sending it
		// elsewhere would leak it and fail anyway.
		return reject(http.StatusForbidden, "fallback provider "+p.Name+" needs a pg_ key; passthrough keys only reach "+primary.Name)
	}
	return h.providerBudget(x, p.Name)
}

func (h *Handler) providerBudget(x *exchange, name string) *rejection {
	bs := &x.snap.Budgets
	if bs.Empty || h.budgets == nil {
		return nil
	}
	if b, ok := bs.Providers.For(name); ok {
		if over := h.budgets.Check(budget.ScopeProvider, name, b, x.start); over != nil {
			return overBudget("provider "+name, over)
		}
	}
	return nil
}
