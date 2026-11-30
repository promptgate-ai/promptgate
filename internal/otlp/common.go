// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"fmt"
	"strconv"
)

// Attr is one attribute. Value is a string, bool, int, int64, float64
// or []string; anything else is written as its text.
type Attr struct {
	Key   string
	Value any
}

// Str, Int, Float and Bool build attributes.
func Str(k, v string) Attr       { return Attr{k, v} }
func Int(k string, v int64) Attr { return Attr{k, v} }
func Float(k string, v float64) Attr {
	return Attr{k, v}
}
func Bool(k string, v bool) Attr { return Attr{k, v} }

// Resource describes the process sending telemetry: service.name and
// friends.
type Resource struct{ Attrs []Attr }

// Scope is the instrumentation scope: who made the telemetry.
type Scope struct{ Name, Version string }

// common.proto: KeyValue{key=1, value=2}; AnyValue{string_value=1,
// bool_value=2, int_value=3, double_value=4, array_value=5};
// ArrayValue{values=1}; InstrumentationScope{name=1, version=2};
// resource.proto: Resource{attributes=1}.

func (p *pb) attrs(field int, as []Attr) {
	for _, a := range as {
		p.message(field, func(p *pb) {
			p.string(1, a.Key)
			p.message(2, func(p *pb) { p.anyValue(a.Value) })
		})
	}
}

func (p *pb) anyValue(v any) {
	switch x := v.(type) {
	case string:
		// An empty string is still a value: write the tag even then.
		p.tag(1, wireBytes)
		p.varint(uint64(len(x)))
		p.b = append(p.b, x...)
	case bool:
		p.tag(2, wireVarint)
		p.varint(map[bool]uint64{false: 0, true: 1}[x])
	case int:
		p.tag(3, wireVarint)
		p.varint(uint64(int64(x)))
	case int64:
		p.tag(3, wireVarint)
		p.varint(uint64(x))
	case float64:
		p.tag(4, wire64)
		p.b = appendFloat(p.b, x)
	case []string:
		p.message(5, func(p *pb) {
			for _, s := range x {
				p.message(1, func(p *pb) { p.anyValue(s) })
			}
		})
	default:
		p.anyValue(fmt.Sprint(x))
	}
}

func (p *pb) resource(field int, r Resource) {
	p.message(field, func(p *pb) { p.attrs(1, r.Attrs) })
}

func (p *pb) scope(field int, s Scope) {
	p.message(field, func(p *pb) {
		p.string(1, s.Name)
		p.string(2, s.Version)
	})
}

// JSON: OTLP/JSON uses lowerCamelCase names, hex ids, enums as numbers
// and 64-bit integers as strings.

func jsonAttrs(as []Attr) []any {
	out := make([]any, 0, len(as))
	for _, a := range as {
		out = append(out, map[string]any{"key": a.Key, "value": jsonValue(a.Value)})
	}
	return out
}

func jsonValue(v any) map[string]any {
	switch x := v.(type) {
	case string:
		return map[string]any{"stringValue": x}
	case bool:
		return map[string]any{"boolValue": x}
	case int:
		return map[string]any{"intValue": strconv.Itoa(x)}
	case int64:
		return map[string]any{"intValue": strconv.FormatInt(x, 10)}
	case float64:
		return map[string]any{"doubleValue": x}
	case []string:
		vals := make([]any, 0, len(x))
		for _, s := range x {
			vals = append(vals, jsonValue(s))
		}
		return map[string]any{"arrayValue": map[string]any{"values": vals}}
	}
	return jsonValue(fmt.Sprint(v))
}

func jsonResource(r Resource) map[string]any { return map[string]any{"attributes": jsonAttrs(r.Attrs)} }

func jsonScope(s Scope) map[string]any { return map[string]any{"name": s.Name, "version": s.Version} }
