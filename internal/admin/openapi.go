// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package admin

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/mcp/control"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// OpenAPI describes the API as an OpenAPI 3.1 document, built from the
// same tool definitions the API serves — it can't describe a resource
// that doesn't exist or miss one that does.
func OpenAPI(mount string) map[string]any {
	paths := map[string]any{}
	for _, d := range control.Defs() {
		path := "/" + strings.ReplaceAll(d.Name, "_", "-")
		op := map[string]any{
			"operationId": strings.ReplaceAll(d.Name, "_", "-"),
			"summary":     d.Description,
			"responses":   responses(d.Write, d.Output),
		}
		if d.Write {
			op["tags"] = []string{"actions"}
			op["requestBody"] = map[string]any{"required": true,
				"content": map[string]any{"application/json": map[string]any{"schema": d.Schema}}}
			op["parameters"] = []any{map[string]any{"name": "If-Match", "in": "header", "required": false,
				"description": "the ETag of an earlier GET: refuses the change (412) if the configuration changed since",
				"schema":      map[string]string{"type": "string"}}}
			paths[path] = map[string]any{"post": op}
			continue
		}
		op["tags"] = []string{"resources"}
		op["parameters"] = queryParams(d.Schema)
		paths[path] = map[string]any{"get": op}
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "PromptGate Management API", "version": Version + " (PromptGate " + version.Version + ")",
			"description": "PromptGate's state and changes over HTTP. Every call needs a pg_ key with control: read " +
				"(resources) or control: write (actions) as Authorization: Bearer."},
		"servers":  []any{map[string]string{"url": mount + "/" + Version}},
		"security": []any{map[string]any{"pgKey": []string{}}},
		"paths":    paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{"pgKey": map[string]string{"type": "http", "scheme": "bearer",
				"description": "a PromptGate key (pg_…) with control: read or write"}},
			"schemas": map[string]any{"Error": jsontext.Value(`{"type":"object","required":["error"],"properties":{"error":` +
				`{"type":"object","required":["type","message"],"properties":{"type":{"type":"string"},"message":{"type":"string"}}}}}`)},
		},
	}
}

// queryParams turns a tool's argument schema into query parameters.
func queryParams(schema jsontext.Value) []any {
	var s struct {
		Properties map[string]jsontext.Value `json:"properties"`
	}
	_ = json.Unmarshal(schema, &s)
	out := []any{}
	for _, name := range sortedKeys(s.Properties) {
		out = append(out, map[string]any{"name": name, "in": "query", "required": false, "schema": s.Properties[name]})
	}
	return out
}

func responses(write bool, output jsontext.Value) map[string]any {
	errRef := func(desc string) map[string]any {
		return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{
			"schema": map[string]string{"$ref": "#/components/schemas/Error"}}}}
	}
	r := map[string]any{
		"200": map[string]any{"description": "the result", "content": map[string]any{"application/json": map[string]any{
			"schema": output}}},
		"400": errRef("a parameter or argument is unknown or malformed"),
		"401": errRef("no pg_ key, or an unknown one"),
		"403": errRef("the key lacks the control level"),
		"409": errRef("unavailable here (logging.store off) or a conflict with the current state"),
	}
	if write {
		r["404"] = errRef("the key, endpoint, limit or API doesn't exist")
		r["412"] = errRef("If-Match named an older version of the configuration")
		r["422"] = errRef("the change was refused, e.g. the config would be invalid")
		r["500"] = errRef("saved, but the audit trail or loading it failed")
	}
	return r
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
