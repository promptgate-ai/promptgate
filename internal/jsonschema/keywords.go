// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonschema

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
)

type keyword func(c *compiler, n *node, v any, at string) error

// keywords are the validation keywords this package implements.
var keywords map[string]keyword

func init() {
	keywords = map[string]keyword{
		"$ref": func(c *compiler, n *node, v any, at string) error {
			s, ok := v.(string)
			if !ok {
				return fmt.Errorf("%s: must be a string", at)
			}
			n.ref = s
			c.refs = append(c.refs, n)
			return nil
		},
		"type": func(_ *compiler, n *node, v any, at string) error {
			list, ok := v.([]any)
			if !ok {
				list = []any{v}
			}
			for _, t := range list {
				s, ok := t.(string)
				if !ok || !validType(s) {
					return fmt.Errorf("%s: %v is not a JSON type", at, t)
				}
				n.types = append(n.types, s)
			}
			return nil
		},
		"enum": func(_ *compiler, n *node, v any, at string) error {
			list, ok := v.([]any)
			if !ok {
				return fmt.Errorf("%s: must be an array", at)
			}
			n.enum = list
			return nil
		},
		"const":                func(_ *compiler, n *node, v any, _ string) error { n.constant = &v; return nil },
		"properties":           schemaMap(func(n *node) *map[string]*node { return &n.properties }),
		"patternProperties":    patternProperties,
		"additionalProperties": schemaOne(func(n *node) **node { return &n.additional }),
		"items":                schemaOne(func(n *node) **node { return &n.items }),
		"prefixItems":          schemaList(func(n *node) *[]*node { return &n.prefix }),
		"not":                  schemaOne(func(n *node) **node { return &n.not }),
		"allOf":                schemaList(func(n *node) *[]*node { return &n.allOf }),
		"anyOf":                schemaList(func(n *node) *[]*node { return &n.anyOf }),
		"oneOf":                schemaList(func(n *node) *[]*node { return &n.oneOf }),
		"required": func(_ *compiler, n *node, v any, at string) error {
			list, ok := v.([]any)
			if !ok {
				return fmt.Errorf("%s: must be an array of strings", at)
			}
			for _, r := range list {
				s, ok := r.(string)
				if !ok {
					return fmt.Errorf("%s: must be an array of strings", at)
				}
				n.required = append(n.required, s)
			}
			return nil
		},
		"minProperties": count(func(n *node) **int { return &n.minProps }),
		"maxProperties": count(func(n *node) **int { return &n.maxProps }),
		"minItems":      count(func(n *node) **int { return &n.minItems }),
		"maxItems":      count(func(n *node) **int { return &n.maxItems }),
		"minLength":     count(func(n *node) **int { return &n.minLen }),
		"maxLength":     count(func(n *node) **int { return &n.maxLen }),
		"uniqueItems": func(_ *compiler, n *node, v any, at string) error {
			b, ok := v.(bool)
			if !ok {
				return fmt.Errorf("%s: must be a boolean", at)
			}
			n.unique = b
			return nil
		},
		"pattern": func(_ *compiler, n *node, v any, at string) error {
			re, err := compileRE(v, at)
			n.pattern = re
			return err
		},
		"format": func(_ *compiler, n *node, v any, at string) error {
			s, ok := v.(string)
			if !ok {
				return fmt.Errorf("%s: must be a string", at)
			}
			if _, known := formats[s]; !known {
				return fmt.Errorf("%s: format %q is not supported (supported: %s)", at, s, formatNames())
			}
			n.format = s
			return nil
		},
		"minimum":          number(func(n *node) **float64 { return &n.minimum }),
		"maximum":          number(func(n *node) **float64 { return &n.maximum }),
		"exclusiveMinimum": number(func(n *node) **float64 { return &n.exclMin }),
		"exclusiveMaximum": number(func(n *node) **float64 { return &n.exclMax }),
		"multipleOf": func(c *compiler, n *node, v any, at string) error {
			if err := number(func(n *node) **float64 { return &n.multipleOf })(c, n, v, at); err != nil {
				return err
			}
			if *n.multipleOf <= 0 {
				return fmt.Errorf("%s: must be greater than 0", at)
			}
			return nil
		},
	}
}

func validType(s string) bool {
	switch s {
	case "null", "boolean", "object", "array", "number", "integer", "string":
		return true
	}
	return false
}

func schemaOne(field func(*node) **node) keyword {
	return func(c *compiler, n *node, v any, at string) error {
		sub, err := c.compile(v, at)
		*field(n) = sub
		return err
	}
}

func schemaList(field func(*node) *[]*node) keyword {
	return func(c *compiler, n *node, v any, at string) error {
		list, ok := v.([]any)
		if !ok || len(list) == 0 {
			return fmt.Errorf("%s: must be a non-empty array of schemas", at)
		}
		for i, s := range list {
			sub, err := c.compile(s, fmt.Sprintf("%s/%d", at, i))
			if err != nil {
				return err
			}
			*field(n) = append(*field(n), sub)
		}
		return nil
	}
}

func schemaMap(field func(*node) *map[string]*node) keyword {
	return func(c *compiler, n *node, v any, at string) error {
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: must be an object of schemas", at)
		}
		out := make(map[string]*node, len(m))
		for _, k := range sortedKeys(m) {
			sub, err := c.compile(m[k], at+"/"+escape(k))
			if err != nil {
				return err
			}
			out[k] = sub
		}
		*field(n) = out
		return nil
	}
}

func patternProperties(c *compiler, n *node, v any, at string) error {
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s: must be an object of schemas", at)
	}
	for _, k := range sortedKeys(m) {
		re, err := compileRE(k, at)
		if err != nil {
			return err
		}
		sub, err := c.compile(m[k], at+"/"+escape(k))
		if err != nil {
			return err
		}
		n.patterns = append(n.patterns, patternNode{re, sub})
	}
	return nil
}

func compileRE(v any, at string) (*regexp.Regexp, error) {
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("%s: must be a string", at)
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, fmt.Errorf("%s: pattern %q is not supported (Go RE2 syntax, no look-around): %w", at, s, err)
	}
	return re, nil
}

func count(field func(*node) **int) keyword {
	return func(_ *compiler, n *node, v any, at string) error {
		f, ok := toFloat(v)
		if !ok || f < 0 || f != math.Trunc(f) || f > math.MaxInt32 {
			return fmt.Errorf("%s: must be a non-negative integer", at)
		}
		i := int(f)
		*field(n) = &i
		return nil
	}
}

func number(field func(*node) **float64) keyword {
	return func(_ *compiler, n *node, v any, at string) error {
		f, ok := toFloat(v)
		if !ok {
			return fmt.Errorf("%s: must be a number", at)
		}
		*field(n) = &f
		return nil
	}
}

func toFloat(v any) (float64, bool) {
	num, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := num.Float64()
	return f, err == nil
}
