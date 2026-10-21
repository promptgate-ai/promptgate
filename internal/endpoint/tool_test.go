// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestToolSchemas(t *testing.T) {
	c := ticket()
	c.Variables["body"] = config.Variable{Type: config.VarText, MaxLength: 20, Description: "The ticket."}
	e, err := Compile("ticket", c)
	if err != nil {
		t.Fatal(err)
	}
	in, out := e.ToolSchemas()
	var s struct {
		Type       string                    `json:"type"`
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
	}
	if err := json.Unmarshal(in, &s); err != nil || s.Type != "object" || out != nil {
		t.Fatalf("schema %s / %s: %v", in, out, err)
	}
	p := s.Properties
	if p["count"]["type"] != "integer" || p["count"]["maximum"] != 100.0 || p["priority"]["enum"] == nil ||
		p["due"]["format"] != "date" || p["urgent"]["type"] != "boolean" || p["urgent"]["default"] != false ||
		p["body"]["maxLength"] != 20.0 || p["body"]["description"] != "The ticket." {
		t.Errorf("properties = %v", p)
	}
	if strings.Join(s.Required, ",") != "body,count,priority" {
		t.Errorf("required = %v", s.Required)
	}
	body, _ := e.ToolArguments([]byte(`{"body":"hi"}`))
	if string(body) != `{"stream":false,"variables":{"body":"hi"}}` {
		t.Errorf("variables body = %s", body)
	}

	msgs, err := Compile("chat", config.Endpoint{Model: "m", System: "Be brief."})
	if err != nil {
		t.Fatal(err)
	}
	if in, _ := msgs.ToolSchemas(); !strings.Contains(string(in), `"required":["input"]`) {
		t.Errorf("messages schema = %s", in)
	}
	if body, _ := msgs.ToolArguments([]byte(`{"input":"hello"}`)); !strings.Contains(string(body), `"messages":[{"content":"hello","role":"user"}]`) {
		t.Errorf("messages body = %s", body)
	}
	if _, err := msgs.ToolArguments([]byte(`[1]`)); err == nil {
		t.Error("arguments must be an object")
	}

	schema, err := Compile("schema", config.Endpoint{Model: "m", Template: "{{ q }}",
		InputSchema:  map[string]any{"properties": map[string]any{"q": map[string]any{"type": "string"}}},
		OutputSchema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}})
	if err != nil {
		t.Fatal(err)
	}
	in, out = schema.ToolSchemas()
	if !strings.Contains(string(in), `"type":"object"`) || !strings.Contains(string(out), `"properties"`) {
		t.Errorf("input_schema %s / output %s", in, out)
	}
	list, err := Compile("list", config.Endpoint{Model: "m", Template: "{{ x }}", Variables: map[string]config.Variable{"x": {}},
		OutputSchema: map[string]any{"type": "array"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, out := list.ToolSchemas(); out != nil {
		t.Errorf("an array output schema is no MCP output schema: %s", out)
	}
}
