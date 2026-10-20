// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/promptgate-ai/promptgate/internal/ratelimit"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// limit enforces the rates of the caller's pg_ key, its end user, the
// AI Gateway endpoint and the model alias. A request takes one token from each or from none. Provider rates are
// taken per attempt (takeProvider), so a fallback can step in for a
// provider that is at its limit.
func limit(h *Engine, x *exchange) *rejection {
	ls := &x.snap.Limits
	if ls.Empty {
		return nil
	}
	if m := x.dec.Managed; m != nil {
		if rej := h.take(x, ratelimit.ScopeKey, ls.Keys, m.Name, "key"); rej != nil {
			return rej
		}
	}
	if u := x.user.ID; u != "" {
		if rej := h.takeUser(x, ls.Users, u); rej != nil {
			h.refund(x)
			return rej
		}
	}
	if ep := x.endpointSlug(); ep != "" {
		if rej := h.take(x, ratelimit.ScopeEndpoint, ls.Endpoints, ep, "endpoint"); rej != nil {
			h.refund(x)
			return rej
		}
	}
	if a := x.alias; a != nil {
		if rej := h.take(x, ratelimit.ScopeModel, ls.Models, a.Name, "model"); rej != nil {
			h.refund(x)
			return rej
		}
	}
	return nil
}

// takeProvider spends a token of the candidate's provider rate.
func (h *Engine) takeProvider(x *exchange, c selection) *rejection {
	if x.snap.Limits.Empty {
		return nil
	}
	n := len(x.taken)
	rej := h.take(x, ratelimit.ScopeProvider, x.snap.Limits.Providers, c.provider.Name, "provider")
	x.taken = x.taken[:n] // provider tokens are spent once the provider is called
	return rej
}

func (h *Engine) take(x *exchange, scope ratelimit.Scope, rs snapshot.RuleSet, name, kind string) *rejection {
	r, ok := rs.For(name)
	if !ok {
		return nil
	}
	k := ratelimit.Key{Scope: scope, Name: name}
	granted, wait := h.limiter.Take(k, r.Rule, x.start)
	if granted {
		x.taken = append(x.taken, k)
		return nil
	}
	return tooMany("rate limit exceeded for "+kind+" "+name+" ("+r.Text+")", wait)
}

// takeUser spends a token of the end user's rate, counted per key. The
// refusal names no id: it is logged, and with users.log: hashed the log
// must not hold ids in clear.
func (h *Engine) takeUser(x *exchange, rs snapshot.RuleSet, user string) *rejection {
	r, ok := rs.For(user)
	if !ok {
		return nil
	}
	k := ratelimit.Key{Scope: ratelimit.ScopeUser, Name: ratelimit.UserName(x.ev.Key, user)}
	granted, wait := h.limiter.Take(k, r.Rule, x.start)
	if granted {
		x.taken = append(x.taken, k)
		return nil
	}
	return tooMany("rate limit exceeded for this user ("+r.Text+")", wait)
}

// refund returns the key and model tokens of a request that never reached
// a provider, so one refusal doesn't cost the caller twice.
func (h *Engine) refund(x *exchange) {
	for _, k := range x.taken {
		h.limiter.Refund(k)
	}
	x.taken = x.taken[:0]
}

func tooMany(msg string, wait time.Duration) *rejection {
	secs := int(math.Ceil(wait.Seconds()))
	return &rejection{status: http.StatusTooManyRequests, msg: msg,
		header: map[string]string{"Retry-After": strconv.Itoa(max(secs, 1))}}
}
