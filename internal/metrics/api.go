// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/netguard"
)

// recordAPI books an API Gateway request: Provider is the API, Model
// the method. Requests for unknown APIs count under api "".
func (c *Collector) recordAPI(e event.Event) {
	r, m := c.reg, &c.m
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inc(m.apiRequests, 1, e.Provider, e.Model, e.Key, statusText(e.Status))
	r.observe(m.apiDuration, e.Duration.Seconds(), e.Provider)
	if netguard.IsBlocked(e.Err) {
		r.inc(m.ssrfBlocked, 1, e.Surface.String())
	}
	if e.Guard != "" {
		recordGuard(r, m.guard, e.Guard)
	}
}
