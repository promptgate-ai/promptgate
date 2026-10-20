// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonschema

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// suiteFiles are the official JSON-Schema-Test-Suite files (draft
// 2020-12) for the keywords this package implements.
var suiteFiles = []string{
	"additionalProperties", "allOf", "anyOf", "boolean_schema", "const", "defs", "enum",
	"exclusiveMaximum", "exclusiveMinimum", "items", "maxItems", "maxLength", "maxProperties",
	"maximum", "minItems", "minLength", "minProperties", "minimum", "multipleOf", "not", "oneOf",
	"pattern", "patternProperties", "prefixItems", "properties", "ref", "required", "type", "uniqueItems",
	"optional/format/date", "optional/format/date-time", "optional/format/email",
	"optional/format/ipv4", "optional/format/ipv6", "optional/format/time", "optional/format/uri",
	"optional/format/uuid",
}

// TestOfficialSuite runs the suite when JSONSCHEMA_SUITE points at a
// checkout of github.com/json-schema-org/JSON-Schema-Test-Suite (CI does
// that; nothing of it is vendored). Groups whose schema uses a keyword
// this package rejects are skipped and counted; every other case must
// pass.
func TestOfficialSuite(t *testing.T) {
	dir := os.Getenv("JSONSCHEMA_SUITE")
	if dir == "" {
		t.Skip("JSONSCHEMA_SUITE not set")
	}
	var passed, skipped int
	for _, name := range suiteFiles {
		raw, err := os.ReadFile(filepath.Join(dir, "tests", "draft2020-12", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var groups []struct {
			Description string          `json:"description"`
			Schema      json.RawMessage `json:"schema"`
			Tests       []struct {
				Description string          `json:"description"`
				Data        json.RawMessage `json:"data"`
				Valid       bool            `json:"valid"`
			} `json:"tests"`
		}
		if err := json.Unmarshal(raw, &groups); err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			s, err := Compile(g.Schema)
			if err != nil {
				if !strings.Contains(err.Error(), "not supported") {
					t.Errorf("%s / %s: %v", name, g.Description, err)
				}
				skipped += len(g.Tests)
				continue
			}
			for _, c := range g.Tests {
				if got := s.Validate(c.Data) == nil; got != c.Valid {
					t.Errorf("%s / %s / %s: valid = %v, want %v", name, g.Description, c.Description, got, c.Valid)
				}
				passed++
			}
		}
	}
	t.Logf("official suite: %d cases pass, %d skipped (unsupported keywords)", passed, skipped)
}
