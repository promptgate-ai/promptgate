// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import "strings"

// GroupChange holds the audit trail's actions: every change, sign-in
// and sign-out is published under its action.
const GroupChange = "change"

// AuditPruned is the action of the entry retention leaves behind.
const AuditPruned = "audit.pruned"

// changes lists the audit actions with what they record.
var changes = []Kind{
	{"auth.login", GroupChange, "a web UI user signed in"},
	{"auth.login_failed", GroupChange, "a web UI sign-in failed"},
	{"auth.logout", GroupChange, "a web UI user signed out"},
	{"auth.password_failed", GroupChange, "a password change failed: wrong current password"},
	{"user.created", GroupChange, "a web UI user was added"},
	{"user.deleted", GroupChange, "a web UI user was removed"},
	{"user.password_changed", GroupChange, "a user changed their password"},
	{"user.password_reset", GroupChange, "an admin or the CLI set a user's password"},
	{"config.changed", GroupChange, "the config file was edited as a whole"},
	{"provider.changed", GroupChange, "providers or models changed"},
	{"pricing.changed", GroupChange, "a price was set or removed"},
	{"budget.changed", GroupChange, "budgets changed"},
	{"limit.changed", GroupChange, "rate limits changed"},
	{"guardrail.changed", GroupChange, "guardrails changed"},
	{"key.created", GroupChange, "a pg_ key was created"},
	{"key.changed", GroupChange, "a pg_ key's permissions changed"},
	{"key.rotated", GroupChange, "a pg_ key got a new secret"},
	{"key.disabled", GroupChange, "a pg_ key was revoked"},
	{"key.enabled", GroupChange, "a revoked pg_ key was enabled"},
	{"key.deleted", GroupChange, "a pg_ key was deleted"},
	{"endpoint.changed", GroupChange, "an AI Gateway endpoint was created or edited"},
	{"endpoint.disabled", GroupChange, "an endpoint was disabled"},
	{"endpoint.enabled", GroupChange, "an endpoint was enabled"},
	{"endpoint.deleted", GroupChange, "an endpoint was deleted"},
	{"endpoint.restored", GroupChange, "an endpoint was restored to an earlier version"},
	{"endpoint.evaluated", GroupChange, "an endpoint's evals were run"},
	{"api.created", GroupChange, "an API Gateway API was added"},
	{"api.changed", GroupChange, "an API was edited"},
	{"api.disabled", GroupChange, "an API was disabled"},
	{"api.enabled", GroupChange, "an API was enabled"},
	{"api.deleted", GroupChange, "an API was removed"},
	{"mcp_server.created", GroupChange, "an MCP server was added"},
	{"mcp_server.changed", GroupChange, "an MCP server was edited"},
	{"mcp_server.disabled", GroupChange, "an MCP server was disabled"},
	{"mcp_server.enabled", GroupChange, "an MCP server was enabled"},
	{"mcp_server.deleted", GroupChange, "an MCP server was removed"},
	{"mcp_server.restarted", GroupChange, "an MCP server was restarted"},
	{"mcp_server.imported", GroupChange, "MCP servers were imported from agent configs"},
	{"tool.approved", GroupChange, "a person approved an MCP tool call held by a key's approve"},
	{"tool.declined", GroupChange, "a person declined (or dismissed) an MCP tool call held by a key's approve"},
	{"tool.accepted", GroupChange, "a person accepted a changed MCP tool definition held by the server's pin"},
	{"tool.unpinned", GroupChange, "a person dropped the pins of an MCP server or tool, to pin them afresh"},
	{"oauth.created", GroupChange, "an OAuth connection was added"},
	{"oauth.changed", GroupChange, "an OAuth connection was edited"},
	{"oauth.deleted", GroupChange, "an OAuth connection was removed"},
	{"oauth.connected", GroupChange, "an OAuth connection got its token"},
	{"oauth.refreshed", GroupChange, "an OAuth token was renewed by hand"},
	{"oauth.disconnected", GroupChange, "an OAuth connection's token was revoked and forgotten"},
	{"webhook.redelivered", GroupChange, "webhook deliveries were queued again by hand"},
	{"audit.exported", GroupChange, "the audit trail was exported"},
	{AuditPruned, GroupChange, "audit entries past audit.retention were deleted; the entry keeps the chain verifiable"},
}

// legacy maps the action names written before v0.9, and those callers
// still pass, to the catalogue's.
var legacy = map[string]string{
	"login":            "auth.login",
	"login_failed":     "auth.login_failed",
	"logout":           "auth.logout",
	"password_failed":  "auth.password_failed",
	"password":         "user.password_changed",
	"user_add":         "user.created",
	"user_remove":      "user.deleted",
	"user_reset":       "user.password_reset",
	"config_write":     "config.changed",
	"providers_save":   "provider.changed",
	"price_set":        "pricing.changed",
	"price_remove":     "pricing.changed",
	"budgets_save":     "budget.changed",
	"budget_set":       "budget.changed",
	"limits_save":      "limit.changed",
	"limit_set":        "limit.changed",
	"limit_remove":     "limit.changed",
	"guardrails_save":  "guardrail.changed",
	"key_create":       "key.created",
	"key_update":       "key.changed",
	"key_rotate":       "key.rotated",
	"key_disable":      "key.disabled",
	"key_enable":       "key.enabled",
	"key_delete":       "key.deleted",
	"endpoint_save":    "endpoint.changed",
	"endpoint_update":  "endpoint.changed",
	"endpoint_disable": "endpoint.disabled",
	"endpoint_enable":  "endpoint.enabled",
	"endpoint_delete":  "endpoint.deleted",
	"endpoint_restore": "endpoint.restored",
	"evals":            "endpoint.evaluated",
	"api_create":       "api.created",
	"api_save":         "api.changed",
	"api_set":          "api.changed",
	"api_disable":      "api.disabled",
	"api_enable":       "api.enabled",
	"api_delete":       "api.deleted",
	"mcp_create":       "mcp_server.created",
	"mcp_save":         "mcp_server.changed",
	"mcp_disable":      "mcp_server.disabled",
	"mcp_enable":       "mcp_server.enabled",
	"mcp_delete":       "mcp_server.deleted",
	"mcp_restart":      "mcp_server.restarted",
	"oauth_create":     "oauth.created",
	"oauth_save":       "oauth.changed",
	"oauth_delete":     "oauth.deleted",
	"oauth_connect":    "oauth.connected",
	"oauth_disconnect": "oauth.disconnected",
}

// Action returns the catalogue name of an audit action. Catalogue names
// pass unchanged; the control plane's tools logged before v0.9 as
// "mcp_<tool>" map like the tool; anything else keeps its name with the
// first "_" made a ".".
func Action(a string) string {
	if c, ok := legacy[a]; ok {
		return c
	}
	if strings.Contains(a, ".") {
		return a
	}
	if rest, ok := strings.CutPrefix(a, "mcp_"); ok {
		if c, ok := legacy[rest]; ok {
			return c
		}
	}
	if i := strings.IndexByte(a, '_'); i > 0 {
		return a[:i] + "." + a[i+1:]
	}
	return "other." + a
}
