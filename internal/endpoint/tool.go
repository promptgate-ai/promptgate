// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// ToolSchemas describe the endpoint as an MCP tool. input is the JSON
// Schema of the tool's arguments: the input_schema, the variables as a
// schema, or one "input" string for an endpoint that takes messages.
// output is the output_schema when it describes an object — MCP output
// schemas must — and nil otherwise.
func (e *Endpoint) ToolSchemas() (input, output []byte) {
	switch {
	case e.Input != nil:
		input, _ = json.Marshal(e.Config.InputSchema)
		if out, _, err := jsonsniff.SetIfAbsent(input, "type", []byte(`"object"`)); err == nil {
			input = out
		}
	case e.Messages:
		input = []byte(`{"type":"object","properties":{"input":{"type":"string","description":"The message for the endpoint."}},"required":["input"]}`)
	default:
		input = e.varsSchema()
	}
	if len(e.OutputJSON) > 0 {
		var head struct {
			Type any `json:"type"`
		}
		if json.Unmarshal(e.OutputJSON, &head) == nil && head.Type == "object" {
			output = e.OutputJSON
		}
	}
	return input, output
}

// ToolArguments turns a tool call's arguments into the endpoint's
// request body: the variables, or one user message from "input".
func (e *Endpoint) ToolArguments(args []byte) ([]byte, error) {
	if len(args) == 0 {
		args = []byte("{}")
	}
	if !e.Messages {
		return json.Marshal(map[string]any{"variables": json.RawMessage(args), "stream": false})
	}
	var in struct {
		Input string `json:"input"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"messages": []map[string]string{{"role": "user", "content": in.Input}}, "stream": false})
}

// varsSchema writes the typed variables as a JSON Schema object.
func (e *Endpoint) varsSchema() []byte {
	props := map[string]map[string]any{}
	required := []string{}
	for _, v := range e.Vars {
		c := e.Config.Variables[v.Name]
		p := map[string]any{}
		switch v.Type {
		case config.VarInt:
			p["type"] = "integer"
		case config.VarFloat:
			p["type"] = "number"
		case config.VarBool:
			p["type"] = "boolean"
		case config.VarDate:
			p["type"], p["format"] = "string", "date"
		case config.VarEnum:
			p["type"], p["enum"] = "string", c.Values
		default: // string, text
			p["type"] = "string"
		}
		if c.Description != "" {
			p["description"] = c.Description
		}
		if c.Default != nil {
			p["default"] = c.Default
		}
		if c.MaxLength > 0 {
			p["maxLength"] = c.MaxLength
		}
		if c.Pattern != "" {
			p["pattern"] = c.Pattern
		}
		if c.Min != nil {
			p["minimum"] = *c.Min
		}
		if c.Max != nil {
			p["maximum"] = *c.Max
		}
		props[v.Name] = p
		if v.Required {
			required = append(required, v.Name)
		}
	}
	out, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": required})
	return out
}
