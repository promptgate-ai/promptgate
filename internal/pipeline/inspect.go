// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// StatusGuardBlocked answers requests a guardrail refused, as in
// PromptGate v1 (and what pgfuzz expects).
const StatusGuardBlocked = http.StatusUnprocessableEntity

// inspect runs the guardrails of the request's scope (global, alias,
// key). A block refuses the request before any provider is chosen; a
// mask rewrites the body every candidate starts from.
func inspect(h *Engine, x *exchange) *rejection {
	g := x.snap.Guards
	if g.Empty() {
		return nil
	}
	alias := ""
	if x.alias != nil {
		alias = x.alias.Name
	}
	set, err := g.For(alias, x.endpointSlug(), x.ev.Key)
	if err != nil {
		return reject(http.StatusInternalServerError, "guardrail configuration error: "+err.Error())
	}
	if set == nil {
		return nil
	}
	x.answers = set.Answers()
	req := &guard.Request{Key: x.ev.Key, Alias: alias, Time: x.start, IP: clientip.From(x.r, x.snap.TrustedProxies),
		Ctx: x.r.Context(), LLM: guardLLM{h.fwd, x.snap.Providers}}
	res, err := set.Inspect(x.body, req)
	if err != nil {
		return reject(http.StatusBadRequest, err.Error())
	}
	x.ev.Guard, x.vault = res.Summary(), res.Vault
	x.ev.Saved, x.ev.DrySaved = int64(res.Saved), int64(res.DrySaved)
	if res.Blocked != nil {
		status := StatusGuardBlocked
		if res.Status != 0 {
			status = res.Status
		}
		return reject(status, res.Message)
	}
	if res.Rewritten {
		// Masked: offsets of model and stream moved.
		x.body = res.Body
		if err := jsonsniff.FindInto(x.body, x.fields[:], sniffKeys...); err != nil {
			return reject(http.StatusBadRequest, "request body is not valid JSON")
		}
	}
	return nil
}
