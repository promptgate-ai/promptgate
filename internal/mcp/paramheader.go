// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// ParamHeader is one tool parameter a server wants mirrored into an
// Mcp-Param-{Name} header (the x-mcp-header schema extension).
type ParamHeader struct {
	Name string   // header name part, as the server wrote it
	Path []string // chain of properties keys from the schema root
	Type string   // string, integer or boolean
}

// ParamHeaders reads the x-mcp-header annotations of a tool's input
// schema. A tool whose annotations break the spec's rules — not a token,
// duplicated, on a non-primitive, or not reachable through properties
// alone — is an error; clients must then leave the tool out.
func ParamHeaders(inputSchema jsontext.Value) ([]ParamHeader, error) {
	if len(inputSchema) == 0 {
		return nil, nil
	}
	var root any
	if err := json.Unmarshal(inputSchema, &root); err != nil {
		return nil, fmt.Errorf("inputSchema: %w", err)
	}
	var out []ParamHeader
	seen := map[string]bool{}
	var walk func(node any, path []string, reachable bool) error
	walk = func(node any, path []string, reachable bool) error {
		switch n := node.(type) {
		case []any:
			for _, v := range n {
				if err := walk(v, nil, false); err != nil {
					return err
				}
			}
		case map[string]any:
			if v, ok := n["x-mcp-header"]; ok {
				h, err := paramHeader(v, n["type"], path, reachable)
				if err != nil {
					return err
				}
				if seen[strings.ToLower(h.Name)] {
					return fmt.Errorf("x-mcp-header %q used twice", h.Name)
				}
				seen[strings.ToLower(h.Name)] = true
				out = append(out, h)
			}
			for k, v := range n {
				switch k {
				case "x-mcp-header", "const", "default", "enum", "examples":
					continue // data, not schemas
				case "properties":
					if props, ok := v.(map[string]any); ok {
						for name, sub := range props {
							if err := walk(sub, append(path[:len(path):len(path)], name), reachable); err != nil {
								return err
							}
						}
						continue
					}
				}
				if err := walk(v, nil, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk(root, nil, true)
}

func paramHeader(name, typ any, path []string, reachable bool) (ParamHeader, error) {
	s, _ := name.(string)
	if !isToken(s) {
		return ParamHeader{}, fmt.Errorf("x-mcp-header %q is not a header name", s)
	}
	if !reachable || len(path) == 0 {
		return ParamHeader{}, fmt.Errorf("x-mcp-header %q is not reachable through properties", s)
	}
	t, _ := typ.(string)
	if t != "string" && t != "integer" && t != "boolean" {
		return ParamHeader{}, fmt.Errorf("x-mcp-header %q is on a %q parameter, not string, integer or boolean", s, t)
	}
	return ParamHeader{Name: s, Path: path, Type: t}, nil
}

// isToken: RFC 9110 tchar, at least one.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

// SetParamHeaders adds an Mcp-Param-{Name} header for every annotated
// parameter present in arguments. Absent, null or mistyped values get no
// header — the server judges the call, PromptGate doesn't invent values.
func SetParamHeaders(h http.Header, params []ParamHeader, arguments jsontext.Value) {
	if len(params) == 0 || len(arguments) == 0 {
		return
	}
	var args any
	if json.Unmarshal(arguments, &args) != nil {
		return
	}
	for _, p := range params {
		if v, ok := headerString(lookup(args, p.Path), p.Type); ok {
			h.Set(HeaderParamPrefix+p.Name, EncodeHeaderValue(v))
		}
	}
}

func lookup(v any, path []string) any {
	for _, k := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

const maxSafeInt = 1<<53 - 1

func headerString(v any, typ string) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, typ == "string"
	case bool:
		return strconv.FormatBool(x), typ == "boolean"
	case float64:
		if typ != "integer" || x != math.Trunc(x) || math.Abs(x) > maxSafeInt {
			return "", false
		}
		return strconv.FormatInt(int64(x), 10), true
	}
	return "", false
}
