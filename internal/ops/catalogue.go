// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"fmt"
	"strings"
)

// Groups of the catalogue.
const (
	GroupRuntime = "runtime"
	GroupHealth  = "health"
)

// Kind describes one event type.
type Kind struct {
	Type, Group, Doc string
}

// Event types.
const (
	BudgetExceeded    = "budget.exceeded"
	BudgetWarning     = "budget.warning"
	LimitExceeded     = "limit.exceeded"
	GuardrailBlocked  = "guardrail.blocked"
	AnomalyDetected   = "anomaly.detected"
	AnomalyResolved   = "anomaly.resolved"
	ProviderFailing   = "provider.failing"
	ProviderRecovered = "provider.recovered"
	MCPServerDown     = "mcp.server_down"
	MCPServerUp       = "mcp.server_up"
	MCPToolChanged    = "mcp.tool_changed"
	OAuthReconnect    = "oauth.needs_reconnect"
	LogDropped        = "log.dropped"
	ListUpdated       = "list.updated"
	ListFailed        = "list.failed"
)

var catalogue = []Kind{
	{BudgetExceeded, GroupRuntime, "a budget is used up; once per scope, limit and period"},
	{BudgetWarning, GroupRuntime, "a budget is 80 % used; once per scope, limit and period"},
	{LimitExceeded, GroupRuntime, "a rate limit refused a request; first per bucket and minute"},
	{GuardrailBlocked, GroupRuntime, "a guardrail blocked a request or answer; first per key and guard and minute"},
	{AnomalyDetected, GroupHealth, "an endpoint's error rate, latency or spend left its usual range"},
	{AnomalyResolved, GroupHealth, "an anomaly is over"},
	{ProviderFailing, GroupHealth, "a provider failed 5 requests in a row (fallbacks included)"},
	{ProviderRecovered, GroupHealth, "a failing provider answered again"},
	{MCPServerDown, GroupHealth, "an MCP server could not be reached or its program exited"},
	{MCPServerUp, GroupHealth, "an MCP server that was down answers again"},
	{MCPToolChanged, GroupHealth, "an MCP server changed a tool's definition after it was pinned; once per change, until it is accepted"},
	{OAuthReconnect, GroupHealth, "an OAuth connection lost its token and needs a person to connect it again"},
	{LogDropped, GroupHealth, "the request log dropped entries because the writer could not keep up"},
	{ListUpdated, GroupHealth, "a guardrail list fetched from a URL changed; the guardrails use it from the next request"},
	{ListFailed, GroupHealth, "a guardrail list could not be fetched; the last copy stays in use. Once per run of failures"},
}

// all is the whole catalogue: runtime, health, then the changes.
var all = append(append([]Kind(nil), catalogue...), changes...)

// Catalogue lists every event type.
func Catalogue() []Kind { return append([]Kind(nil), all...) }

// Known reports whether typ is in the catalogue.
func Known(typ string) bool {
	for _, k := range all {
		if k.Type == typ {
			return true
		}
	}
	return false
}

// Match reports whether pattern selects typ: "*" selects all, "budget.*"
// every type starting with "budget.", anything else exactly that type.
func Match(pattern, typ string) bool {
	switch {
	case pattern == "*":
		return true
	case strings.HasSuffix(pattern, ".*"):
		return strings.HasPrefix(typ, pattern[:len(pattern)-1])
	}
	return pattern == typ
}

// MatchAny reports whether any of patterns selects typ.
func MatchAny(patterns []string, typ string) bool {
	for _, p := range patterns {
		if Match(p, typ) {
			return true
		}
	}
	return false
}

// CheckPattern reports a pattern that selects no event type — almost
// always a typo that would silently deliver nothing.
func CheckPattern(pattern string) error {
	for _, k := range all {
		if Match(pattern, k.Type) {
			return nil
		}
	}
	return fmt.Errorf("%q matches no event type (see promptgate events)", pattern)
}
