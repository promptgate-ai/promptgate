// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonschema"
)

// varJSON marks a placeholder fed from an input_schema property: strings
// are inserted as they are, any other value as compact JSON.
const varJSON config.VarType = "json"

func (e *Endpoint) compileSchemas(c config.Endpoint) error {
	var errs []error
	if c.InputSchema != nil {
		s, _, err := compileSchema(c.InputSchema)
		if err != nil {
			errs = append(errs, fmt.Errorf("input_schema: %w", err))
		}
		e.Input = s
	}
	if c.OutputSchema != nil {
		s, raw, err := compileSchema(c.OutputSchema)
		if err != nil {
			errs = append(errs, fmt.Errorf("output_schema: %w", err))
		}
		e.Output, e.OutputJSON = s, raw
	}
	return errors.Join(errs...)
}

func compileSchema(v any) (*jsonschema.Schema, []byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, nil, err
	}
	s, err := jsonschema.Compile(raw)
	return s, raw, err
}

// schemaValues checks a variables object against the input_schema and
// returns the placeholder values in Vars order.
func (e *Endpoint) schemaValues(obj []byte) ([]string, error) {
	if len(obj) == 0 {
		obj = []byte("{}")
	}
	if err := e.Input.Validate(obj); err != nil {
		var se *jsonschema.Error
		if errors.As(err, &se) {
			return nil, &InputError{Problems: se.Problems}
		}
		return nil, &InputError{Problems: []string{err.Error()}}
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(obj, &m); err != nil {
		return nil, &InputError{Problems: []string{"variables must be a JSON object"}}
	}
	vals := make([]string, len(e.Vars))
	for i, v := range e.Vars {
		raw, ok := m[v.Name]
		if !ok || string(raw) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			vals[i] = s
			continue
		}
		var compact json.RawMessage
		if b, err := json.Marshal(raw); err == nil {
			compact = b
		}
		vals[i] = string(compact)
	}
	return vals, nil
}
