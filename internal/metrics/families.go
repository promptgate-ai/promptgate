// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"runtime"
	"runtime/metrics"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/budget"

	"github.com/promptgate-ai/promptgate/internal/version"
)

// families are the exported metrics, in exposition order.
type families struct {
	requests, duration, ttfb, fallbacks, attempts, tokens, cost, guard, saved *family
	inFlight, spendUSD, spendTokens, build, start, goroutines, heap, anomaly  *family
	mcpRequests, mcpDuration, mcpUp                                           *family
	apiRequests, apiDuration, ssrfBlocked                                     *family
	events, eventsDropped, webhookDeliveries, webhookPending, otlpItems       *family
}

// register adds every family. With users, requests, tokens and cost get
// a user label after key.
func register(r *registry, buckets []float64, users bool) families {
	owner := []string{"key"}
	if users {
		owner = append(owner, "user")
	}
	labels := func(head []string, tail ...string) []string {
		return append(append(append([]string(nil), head...), owner...), tail...)
	}
	return families{
		requests: r.add("promptgate_requests_total", "Requests handled, by final status.",
			kindCounter, nil, labels([]string{"route", "provider", "model"}, "status")...),
		duration: r.add("promptgate_request_duration_seconds", "Time from request to the last response byte.",
			kindHistogram, buckets, "route", "provider"),
		ttfb: r.add("promptgate_time_to_first_byte_seconds", "Time from request to the first response byte.",
			kindHistogram, buckets, "route", "provider"),
		fallbacks: r.add("promptgate_fallback_requests_total", "Requests served after at least one fallback, by the provider that served.",
			kindCounter, nil, "route", "provider"),
		attempts: r.add("promptgate_fallback_attempts_total", "Failed attempts that triggered a fallback, by provider and reason.",
			kindCounter, nil, "provider", "reason"),
		tokens: r.add("promptgate_tokens_total", "Tokens reported by providers.",
			kindCounter, nil, labels([]string{"provider", "model"}, "type")...),
		cost: r.add("promptgate_cost_usd_total", "Estimated spend in USD from the configured prices.",
			kindCounter, nil, labels([]string{"provider", "model"})...),
		guard: r.add("promptgate_guardrail_findings_total", "Guardrail findings by guard, action (blocked, masked, redacted, trimmed, logged) and kind.",
			kindCounter, nil, "guard", "action", "kind"),
		saved: r.add("promptgate_token_saver_bytes_total", "Bytes the token saver removed from requests (mode applied), or would have (mode dry_run).",
			kindCounter, nil, "key", "mode"),
		mcpRequests: r.add("promptgate_mcp_requests_total", "MCP gateway requests, by method, server, tool and final status.",
			kindCounter, nil, "method", "server", "tool", "key", "status"),
		mcpDuration: r.add("promptgate_mcp_request_duration_seconds", "Time an MCP gateway request took.",
			kindHistogram, buckets, "method", "server"),
		mcpUp: r.add("promptgate_mcp_server_up", "1 when the last request to the MCP server reached it, 0 when it failed to.",
			kindGauge, nil, "server"),
		apiRequests: r.add("promptgate_api_requests_total", "API Gateway requests, by API, method, key and final status.",
			kindCounter, nil, "api", "method", "key", "status"),
		apiDuration: r.add("promptgate_api_request_duration_seconds", "Time an API Gateway request took, to the last byte.",
			kindHistogram, buckets, "api"),
		ssrfBlocked: r.add("promptgate_ssrf_blocked_total", "Outbound connections refused by the SSRF check, by surface.",
			kindCounter, nil, "surface"),
		events: r.add("promptgate_events_total", "Operational events published, by type (see promptgate events).",
			kindCounter, nil, "type"),
		eventsDropped: r.add("promptgate_events_dropped_total", "Operational events a subscriber lost because its queue was full.",
			kindCounter, nil, "subscriber"),
		webhookDeliveries: r.add("promptgate_webhook_deliveries_total",
			"Webhook delivery attempts since start, by result: delivered, retried (failed, tried again later), given_up, dropped (queue full).",
			kindCounter, nil, "webhook", "result"),
		webhookPending: r.add("promptgate_webhook_pending", "Deliveries waiting in a webhook's queue.",
			kindGauge, nil, "webhook"),
		otlpItems: r.add("promptgate_otlp_items_total",
			"Telemetry items for the OTLP collector since start, by signal (spans, logs, metrics) and result: sent, dropped (queue full), failed (given up).",
			kindCounter, nil, "signal", "result"),
		inFlight: r.add("promptgate_requests_in_flight", "Requests being served.",
			kindGauge, nil),
		spendUSD: r.add("promptgate_spend_usd", "Spend in USD in the current budget period (timezone of budgets.timezone).",
			kindGauge, nil, "scope", "name", "period"),
		spendTokens: r.add("promptgate_spend_tokens", "Tokens in the current budget period.",
			kindGauge, nil, "scope", "name", "period"),
		anomaly: r.add("promptgate_anomaly", "1 while an endpoint's last five minutes are an anomaly for the signal (error_rate, latency_p95, spend).",
			kindGauge, nil, "endpoint", "signal"),
		build: r.add("promptgate_build_info", "Build information; the value is always 1.",
			kindGauge, nil, "version", "goversion"),
		start: r.add("process_start_time_seconds", "Start time of the process since the Unix epoch.",
			kindGauge, nil),
		goroutines: r.add("go_goroutines", "Number of goroutines.",
			kindGauge, nil),
		heap: r.add("go_memstats_heap_alloc_bytes", "Bytes of allocated heap objects.",
			kindGauge, nil),
	}
}

// refreshGauges recomputes the scrape-time values; the caller holds r.mu.
func (c *Collector) refreshGauges() {
	r, m := c.reg, &c.m
	r.set(m.inFlight, float64(c.inFlight.Load()))
	r.set(m.build, 1, version.Version, runtime.Version())
	r.set(m.start, float64(c.start.UnixNano())/1e9)
	r.set(m.goroutines, float64(runtime.NumGoroutine()))
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() == metrics.KindUint64 {
		r.set(m.heap, float64(sample[0].Value.Uint64()))
	}
	if c.anomalies != nil {
		m.anomaly.reset()
		for _, a := range c.anomalies() {
			r.set(m.anomaly, 1, a[0], a[1])
		}
	}
	if c.events != nil {
		published, dropped := c.events()
		for typ, n := range published {
			r.set(m.events, float64(n), typ)
		}
		for sub, n := range dropped {
			r.set(m.eventsDropped, float64(n), sub)
		}
	}
	if c.webhooks != nil {
		m.webhookPending.reset()
		for name, w := range c.webhooks() {
			r.set(m.webhookDeliveries, float64(w.Delivered), name, "delivered")
			r.set(m.webhookDeliveries, float64(w.Retried), name, "retried")
			r.set(m.webhookDeliveries, float64(w.GivenUp), name, "given_up")
			r.set(m.webhookDeliveries, float64(w.Dropped), name, "dropped")
			r.set(m.webhookPending, float64(w.Pending), name)
		}
	}
	if c.otlp != nil {
		for signal, s := range c.otlp() {
			r.set(m.otlpItems, float64(s.Sent), signal, "sent")
			r.set(m.otlpItems, float64(s.Dropped), signal, "dropped")
			r.set(m.otlpItems, float64(s.Failed), signal, "failed")
		}
	}
	if c.budgets == nil {
		return
	}
	m.spendUSD.reset()
	m.spendTokens.reset()
	c.budgets.Each(c.now(), func(scope budget.Scope, name string, s budget.Spend) {
		if scope == budget.ScopeUser {
			if !c.users {
				return // one series per user only with metrics.user_label
			}
			name = strings.Replace(name, "\x00", "/", 1) // key/user
		}
		sc := scope.String()
		r.set(m.spendUSD, s.DayUSD, sc, name, "day")
		r.set(m.spendUSD, s.MonthUSD, sc, name, "month")
		r.set(m.spendTokens, float64(s.DayTokens), sc, name, "day")
		r.set(m.spendTokens, float64(s.MonthTokens), sc, name, "month")
	})
}
