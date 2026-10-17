// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"math"
	"net/http"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/ratelimit"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// limitCheck is one applicable limit of a request.
type limitCheck struct {
	key  ratelimit.Key
	rule snapshot.Rule
	kind string // "key", "model" or "provider", for the error message
}

// limit enforces the configured rates for the caller's pg_ key, the model
// alias and the provider, in that order. A request takes one token from
// each bucket or from none: tokens taken before a refusal are refunded.
func limit(h *Handler, x *exchange) *rejection {
	ls := &x.snap.Limits
	if ls.Empty {
		return nil
	}
	var checks [3]limitCheck
	n := 0
	add := func(scope ratelimit.Scope, rs snapshot.RuleSet, name, kind string) {
		if r, ok := rs.For(name); ok {
			checks[n] = limitCheck{ratelimit.Key{Scope: scope, Name: name}, r, kind}
			n++
		}
	}
	if m := x.dec.Managed; m != nil {
		add(ratelimit.ScopeKey, ls.Keys, m.Name, "key")
	}
	if a := x.sel.alias; a != nil {
		add(ratelimit.ScopeModel, ls.Models, a.Name, "model")
	}
	add(ratelimit.ScopeProvider, ls.Providers, x.sel.provider.Name, "provider")

	for i, c := range checks[:n] {
		ok, wait := h.limiter.Take(c.key, c.rule.Rule, x.start)
		if ok {
			continue
		}
		for _, taken := range checks[:i] {
			h.limiter.Refund(taken.key)
		}
		secs := int(math.Ceil(wait.Seconds()))
		return &rejection{
			status: http.StatusTooManyRequests,
			msg:    "rate limit exceeded for " + c.kind + " " + c.key.Name + " (" + c.rule.Text + ")",
			header: map[string]string{"Retry-After": strconv.Itoa(max(secs, 1))},
		}
	}
	return nil
}
