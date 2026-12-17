// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configschema

import (
	"reflect"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// The loader reads these from strings of its own notation.
var (
	durationType   = reflect.TypeFor[config.Duration]()
	rateType       = reflect.TypeFor[config.Rate]()
	limitType      = reflect.TypeFor[config.Limit]()
	guardrailsType = reflect.TypeFor[config.Guardrails]()
	guardRulesType = reflect.TypeFor[config.GuardRules]()
)

// Patterns of the loader's own notations (RE2, as the validator reads
// them). A ${NAME} reference is replaced before the file is decoded,
// so it stands for any value.
const (
	envPattern      = `^\$\{[A-Za-z_][A-Za-z0-9_]*(:-[^}]*)?\}$`
	goDuration      = `([0-9]*\.?[0-9]+(ns|us|µs|ms|s|m|h))+`
	durationPattern = `^\s*(0|[0-9]+d|` + goDuration + `)\s*$`
	ratePattern     = `^\s*[0-9]+\s*/\s*(s|m|h|d|[0-9]+d|` + goDuration + `)\s*$`
)

// schema describes the YAML a value of type t is decoded from.
func (g *gen) schema(t reflect.Type) map[string]any {
	switch t {
	case durationType:
		return g.ref("duration", func() map[string]any {
			return map[string]any{"type": "string", "pattern": durationPattern,
				"description": `A duration: "250ms", "30s", "15m", "2h", or whole days, "7d".`}
		})
	case rateType:
		return g.ref("rate", rate)
	case limitType:
		return g.ref("limit", func() map[string]any {
			return map[string]any{"description": `A rate limit: "60/m", or {requests: 60/m, burst: 10}.`,
				"anyOf": []any{rate(), map[string]any{"type": "object", "additionalProperties": false,
					"required":   []any{"requests"},
					"properties": map[string]any{"requests": rate(), "burst": scalar("integer")}}}}
		})
	case guardrailsType:
		return g.ref("guardrails", g.guardrails)
	case guardRulesType:
		return g.ref("guardrules", g.guardRules)
	}
	switch t.Kind() {
	case reflect.Pointer:
		return g.schema(t.Elem())
	case reflect.Struct:
		return g.ref(key(t), func() map[string]any { return g.object(t) })
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": g.schema(t.Elem())}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": g.schema(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.String:
		// YAML takes any scalar as a string: fallback_on: [429, 5xx]
		return map[string]any{"type": []any{"string", "number", "boolean"}}
	case reflect.Bool:
		return scalar("boolean")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return scalar("integer")
	case reflect.Float32, reflect.Float64:
		return scalar("number")
	}
	return map[string]any{}
}

// ref puts a schema into $defs once and refers to it.
func (g *gen) ref(name string, build func() map[string]any) map[string]any {
	if _, ok := g.defs[name]; !ok {
		g.defs[name] = map[string]any{} // a placeholder ends a recursion
		g.defs[name] = build()
	}
	return map[string]any{"$ref": "#/$defs/" + name}
}

// scalar is a value of a JSON type, or a ${NAME} reference.
func scalar(typ string) map[string]any {
	return map[string]any{"anyOf": []any{
		map[string]any{"type": typ},
		map[string]any{"type": "string", "pattern": envPattern},
	}}
}

func rate() map[string]any {
	return map[string]any{"type": "string", "pattern": ratePattern,
		"description": `Requests per period: "60/m", "10/s", "1000/h", "5000/d".`}
}
