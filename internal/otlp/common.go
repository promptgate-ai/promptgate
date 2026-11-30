// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"math"
	"strconv"
)

// Attr is one attribute: a string, bool, int, float or string list,
// held without boxing so building a span doesn't allocate per value.
type Attr struct {
	Key  string
	str  string
	num  uint64    // int64, float64 bits or bool
	list *[]string // a pointer keeps Attr small; lists are rare
	kind kind
}

type kind uint8

const (
	kindStr kind = iota
	kindBool
	kindInt
	kindFloat
	kindList
)

// Str, Int, Float, Bool and List build attributes.
func Str(k, v string) Attr           { return Attr{Key: k, str: v} }
func Int(k string, v int64) Attr     { return Attr{Key: k, num: uint64(v), kind: kindInt} }
func Float(k string, v float64) Attr { return Attr{Key: k, num: math.Float64bits(v), kind: kindFloat} }
func Bool(k string, v bool) Attr {
	a := Attr{Key: k, kind: kindBool}
	if v {
		a.num = 1
	}
	return a
}
func List(k string, v []string) Attr { return Attr{Key: k, list: &v, kind: kindList} }

// Value is the attribute's value as a string, bool, int64, float64 or
// []string.
func (a Attr) Value() any {
	switch a.kind {
	case kindBool:
		return a.num == 1
	case kindInt:
		return int64(a.num)
	case kindFloat:
		return math.Float64frombits(a.num)
	case kindList:
		return *a.list
	}
	return a.str
}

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
	for i := range as {
		p.message(field, func(p *pb) {
			p.string(1, as[i].Key)
			p.message(2, func(p *pb) { p.anyValue(&as[i]) })
		})
	}
}

func (p *pb) anyValue(a *Attr) {
	switch a.kind {
	case kindBool:
		p.tag(2, wireVarint)
		p.varint(a.num)
	case kindInt:
		p.tag(3, wireVarint)
		p.varint(a.num)
	case kindFloat:
		p.tag(4, wire64)
		p.b = appendFloat(p.b, math.Float64frombits(a.num))
	case kindList:
		p.message(5, func(p *pb) {
			for _, s := range *a.list {
				p.message(1, func(p *pb) { p.stringValue(s) })
			}
		})
	default:
		p.stringValue(a.str)
	}
}

// stringValue is AnyValue.string_value. An empty string is still a
// value: the tag is written even then.
func (p *pb) stringValue(s string) {
	p.tag(1, wireBytes)
	p.varint(uint64(len(s)))
	p.b = append(p.b, s...)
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
		out = append(out, map[string]any{"key": a.Key, "value": jsonValue(a)})
	}
	return out
}

func jsonValue(a Attr) map[string]any {
	switch a.kind {
	case kindBool:
		return map[string]any{"boolValue": a.num == 1}
	case kindInt:
		return map[string]any{"intValue": strconv.FormatInt(int64(a.num), 10)}
	case kindFloat:
		return map[string]any{"doubleValue": math.Float64frombits(a.num)}
	case kindList:
		vals := make([]any, 0, len(*a.list))
		for _, s := range *a.list {
			vals = append(vals, jsonValue(Attr{str: s}))
		}
		return map[string]any{"arrayValue": map[string]any{"values": vals}}
	}
	return map[string]any{"stringValue": a.str}
}

func jsonResource(r Resource) map[string]any { return map[string]any{"attributes": jsonAttrs(r.Attrs)} }

func jsonScope(s Scope) map[string]any { return map[string]any{"name": s.Name, "version": s.Version} }
