// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import "strings"

// Building blocks of the output schemas.
const (
	str   = `{"type":"string"}`
	num   = `{"type":"number"}`
	inte  = `{"type":"integer"}`
	boo   = `{"type":"boolean"}`
	when  = `{"type":"string","format":"date-time"}`
	strs  = `{"type":"array","items":{"type":"string"}}`
	yamlv = `{"description":"as the config file has it"}`
)

// obj is an object schema: props as name → schema, required names
// marked with a leading !.
func obj(props ...string) string {
	var p, req []string
	for i := 0; i+1 < len(props); i += 2 {
		name := props[i]
		if n, ok := strings.CutPrefix(name, "!"); ok {
			name = n
			req = append(req, `"`+name+`"`)
		}
		p = append(p, `"`+name+`":`+props[i+1])
	}
	s := `{"type":"object","properties":{` + strings.Join(p, ",") + `}`
	if len(req) > 0 {
		s += `,"required":[` + strings.Join(req, ",") + `]`
	}
	return s + `}`
}

func list(item string) string { return `{"type":"array","items":` + item + `}` }

// A webhook delivery, and one with the event it carries.
var (
	deliveryFields = []string{"!id", inte, "!webhook", str, "!event_id", str, "!event_type", str,
		"!state", `{"enum":["pending","delivered","failed"]}`, "!attempts", inte, "!created", when,
		"!last_status", inte, "!last_error", str, "!duration_ms", inte, "next_attempt", when, "done", when}
	deliverySchema     = obj(deliveryFields...)
	deliveryFullSchema = obj(append(deliveryFields, "!payload", `{"type":"string","description":"the event as signed and sent"}`,
		"!response", `{"type":"string","description":"the receiver's answer, its first 2 KB"}`)...)
)

// outputs describe what each tool returns: the Management API's response
// schemas and the MCP tools' outputSchema. A test checks every tool has
// one and that the answers match.
var outputs = map[string]string{
	"stats": obj("!since", when, "!rows", list(obj("group", str, "!requests", inte, "!errors", inte, "!p50_ms", num,
		"!p95_ms", num, "!input_tokens", inte, "!output_tokens", inte, "!cost_usd", num))),
	"logs": obj("!requests", list(obj("!id", inte, "!time", when, "!surface", str, "!route", str, "!provider", str,
		"!model", str, "key", str, "user", str, "endpoint", str, "!status", inte, "!duration_ms", num,
		"!input_tokens", inte, "!output_tokens", inte, "!cost_usd", `{"type":["number","null"]}`, "error", str, "guard", str)),
		"next_before", `{"type":"integer","description":"pass as before for the next page; absent on the last"}`),
	"budgets": obj("!budgets", list(obj("!scope", str, "name", str, "!field", str, "!used", num, "!limit", num))),
	"anomalies": obj("!anomalies", list(obj("!window", when, "!endpoint", str, "!signal", str, "!value", num,
		"!usual", num, "!threshold", num, "!requests", inte))),
	"config": obj("!default_provider", str, "!auth_mode", str,
		"!providers", list(obj("!name", str, "!type", str, "!base_url", str, "!server_key", boo)),
		"!models", `{"type":"object","additionalProperties":{"type":"string"}}`,
		"!mcp_servers", list(obj("!name", str, "!transport", str, "!target", str, "disabled", boo)),
		"!mcp_endpoints", boo, "!limits", yamlv, "!budgets", yamlv, "!guardrails", yamlv,
		"!mounts", `{"type":"object","additionalProperties":{"type":"string"}}`),
	"endpoints": obj("!endpoints", list(obj("!name", str, "!model", str, "description", str, "!version", str,
		"!input", `{"enum":["variables","input_schema","messages"]}`, "variables", strs, "disabled", boo, "!mcp_tool", boo))),
	"keys": obj("!keys", list(obj("!name", str, "!source", `{"enum":["keys_file","config"]}`, "providers", strs,
		"endpoints", strs, "mcp", strs, "apis", strs,
		"access", `{"type":"object","additionalProperties":{"enum":["read","write","full"]}}`, "approve", str, "control", str, "users", str, "disabled", boo))),
	"apis": obj("!mount", str, "!apis", list(obj("!name", str, "!url", str, "methods", strs, "oauth", str,
		"forward", strs, "block", strs, "sets_headers", strs, "private", boo, "disabled", boo))),
	"oauth_connections": obj("!connections", list(obj("!name", str, "preset", str, "!grant", str, "!state", str,
		"scope", str, "expires_at", when, "obtained_at", when, "error", str, "orphan", boo))),

	"webhooks": obj("!webhooks", list(obj("!name", str, "!url", str, "!events", strs,
		"!state", `{"enum":["ok","idle","failing","disabled"]}`, "failing_since", when, "last_error", str,
		"!pending", inte, "!delivered_24h", inte, "!failed_24h", inte, "last_delivered", when))),
	"webhook_deliveries": obj("deliveries", list(deliverySchema), "delivery", deliveryFullSchema,
		"next_before", `{"type":"integer","description":"pass as before for the next page; absent on the last"}`),
	"audit": obj("!entries", list(obj("!seq", inte, "!time", when, "!actor", str, "!action", str, "!detail", str, "!ip", str)),
		"next_before", `{"type":"integer","description":"pass as before for the next page; absent on the last"}`),
	"webhook_test": obj("!name", str, "!delivered", boo, "!status", inte, "!error", str, "!response", str,
		"!event_id", str, "!took_ms", inte),
	"webhook_redeliver": obj("!queued", inte),

	"key_create":       obj("!name", str, "!key", `{"type":"string","description":"the pg_ key, shown once"}`, "!note", str),
	"key_rotate":       obj("!name", str, "!key", `{"type":"string","description":"the new pg_ key, shown once"}`, "!note", str),
	"key_disable":      obj("!name", str, "!disabled", boo),
	"key_enable":       obj("!name", str, "!disabled", boo),
	"endpoint_disable": obj("!name", str, "!disabled", boo),
	"endpoint_enable":  obj("!name", str, "!disabled", boo),
	"endpoint_update":  obj("!name", str, "!changed", strs),
	"limit_set":        obj("!scope", str, "!name", str, "!requests", str, "!burst", inte),
	"limit_remove":     obj("!removed", str),
	"budget_set":       obj("!budgets", yamlv),
	"api_set":          obj("!name", str, "!created", boo, "!changed", strs),
	"api_delete":       obj("!name", str, "!deleted", boo),
}
