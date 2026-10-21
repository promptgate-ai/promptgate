// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/json/jsontext"
	"net/http"
	"testing"
)

func TestParamHeaders(t *testing.T) {
	// The spec's example plus a nested property.
	schema := jsontext.Value(`{"type":"object","properties":{
		"region":{"type":"string","x-mcp-header":"Region"},
		"query":{"type":"string","default":{"x-mcp-header":"NotASchema"}},
		"opts":{"type":"object","properties":{"dry":{"type":"boolean","x-mcp-header":"Dry-Run"},
			"limit":{"type":"integer","x-mcp-header":"Limit"}}}},
		"required":["region","query"]}`)
	hs, err := ParamHeaders(schema)
	if err != nil || len(hs) != 3 {
		t.Fatalf("headers = %+v %v", hs, err)
	}
	h := http.Header{}
	SetParamHeaders(h, hs, jsontext.Value(`{"region":"us-west1","query":"SELECT 1","opts":{"dry":true,"limit":42}}`))
	if h.Get("Mcp-Param-Region") != "us-west1" || h.Get("Mcp-Param-Dry-Run") != "true" || h.Get("Mcp-Param-Limit") != "42" {
		t.Errorf("set = %v", h)
	}
	h = http.Header{}
	SetParamHeaders(h, hs, jsontext.Value(`{"region":"Köln","opts":{"dry":null,"limit":1.5}}`))
	if h.Get("Mcp-Param-Region") != "=?base64?S8O2bG4=?=" || h.Get("Mcp-Param-Dry-Run") != "" || h.Get("Mcp-Param-Limit") != "" {
		t.Errorf("encoded/omitted = %v", h)
	}
	if hs, err := ParamHeaders(nil); hs != nil || err != nil {
		t.Error("no schema, no headers")
	}
}

func TestParamHeadersInvalid(t *testing.T) {
	for name, schema := range map[string]string{
		"not a token":     `{"properties":{"a":{"type":"string","x-mcp-header":"Bad Name"}}}`,
		"empty":           `{"properties":{"a":{"type":"string","x-mcp-header":""}}}`,
		"number type":     `{"properties":{"a":{"type":"number","x-mcp-header":"A"}}}`,
		"object type":     `{"properties":{"a":{"type":"object","x-mcp-header":"A"}}}`,
		"duplicate":       `{"properties":{"a":{"type":"string","x-mcp-header":"X"},"b":{"type":"string","x-mcp-header":"x"}}}`,
		"through items":   `{"properties":{"a":{"type":"array","items":{"type":"string","x-mcp-header":"A"}}}}`,
		"through anyOf":   `{"properties":{"a":{"anyOf":[{"type":"string","x-mcp-header":"A"}]}}}`,
		"through $defs":   `{"$defs":{"d":{"type":"string","x-mcp-header":"A"}}}`,
		"on the root":     `{"type":"string","x-mcp-header":"A"}`,
		"under not reach": `{"anyOf":[{"properties":{"a":{"type":"string","x-mcp-header":"A"}}}]}`,
		"broken json":     `{`,
	} {
		if _, err := ParamHeaders(jsontext.Value(schema)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
