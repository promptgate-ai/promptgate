// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestCompileSchemas(t *testing.T) {
	out := map[string]any{"type": "object"}
	e, err := Compile("e", config.Endpoint{Model: "m", OutputSchema: out})
	if err != nil || e.Output == nil || e.Stream || string(e.OutputJSON) != `{"type":"object"}` {
		t.Fatalf("output schema: %v %+v", err, e)
	}
	in := map[string]any{"type": "object", "properties": map[string]any{"b": map[string]any{}, "a": map[string]any{}}}
	e, err = Compile("e", config.Endpoint{Model: "m", InputSchema: in, Template: "{{ a }}"})
	if err != nil || e.Messages || len(e.Vars) != 2 || e.Vars[0].Name != "a" {
		t.Fatalf("input schema: %v %+v", err, e)
	}
	vals, err := e.Values([]byte(`{"a": {"x": [1, 2]}, "b": "text"}`))
	if err != nil || vals[0] != `{"x":[1,2]}` || vals[1] != "text" {
		t.Errorf("values %q %v", vals, err)
	}
	for name, c := range map[string]config.Endpoint{
		"unsupported keyword": {Model: "m", OutputSchema: map[string]any{"if": map[string]any{}}},
		"unknown placeholder": {Model: "m", InputSchema: in, Template: "{{ c }}"},
		"bad input schema":    {Model: "m", InputSchema: map[string]any{"type": "text"}, Template: "x"},
	} {
		if _, err := Compile("e", c); err == nil {
			t.Errorf("%s: compiled", name)
		}
	}
	if _, err := e.Values([]byte(`[]`)); err == nil || !strings.Contains(err.Error(), "must be object") {
		t.Errorf("not an object: %v", err)
	}
}
