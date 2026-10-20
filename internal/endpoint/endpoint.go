// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package endpoint compiles the AI Gateway's endpoints: prompt templates,
// typed variables and a version id, all checked once at load so a
// request only validates values and concatenates text.
package endpoint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonschema"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// Endpoint is one compiled endpoint.
type Endpoint struct {
	Slug   string
	Config config.Endpoint
	// Version is the first 12 hex digits of the SHA-256 over the
	// canonical config: any change to the endpoint changes it.
	Version  string
	System   *Template
	Template *Template
	// Vars are sorted by name; values are passed in this order.
	Vars []Var
	// Messages is true without variables: clients send messages and
	// Template (if any) wraps each user message via {{ input }}.
	Messages bool
	Stream   bool
	// Params are the request fields the endpoint sets, pre-encoded and
	// sorted; Client marks those a client may override.
	Params []Param
	// Input checks the variables object when the endpoint has an
	// input_schema; Output checks answers, OutputJSON is its JSON text.
	Input, Output *jsonschema.Schema
	OutputJSON    []byte
	// Rules are the compiled routes, in order.
	Rules []Rule
	loc   *time.Location // where time_of_day and weekdays are read
}

// Param is one pre-encoded request field.
type Param struct {
	Key    string
	Raw    []byte
	Client bool
}

// Compile checks and compiles one endpoint config.
func Compile(slug string, c config.Endpoint) (*Endpoint, error) {
	e := &Endpoint{Slug: slug, Config: c, loc: time.UTC}
	canon, err := json.Marshal(c) // map keys sorted: stable across loads
	if err != nil {
		return nil, fmt.Errorf("endpoints.%s: %w", slug, err)
	}
	sum := sha256.Sum256(canon)
	e.Version = hex.EncodeToString(sum[:6])

	for _, k := range sortedKeys(c.Params) {
		raw, err := json.Marshal(c.Params[k])
		if err != nil {
			return nil, fmt.Errorf("endpoints.%s: params.%s: %w", slug, k, err)
		}
		e.Params = append(e.Params, Param{Key: k, Raw: raw, Client: slices.Contains(c.ClientParams, k)})
	}
	var errs []error
	if err := e.compileSchemas(c); err != nil {
		errs = append(errs, err)
	}
	e.Stream = c.Stream == nil && e.Output == nil || c.Stream != nil && *c.Stream
	names := sortedKeys(c.Variables)
	for _, n := range names {
		v, err := compileVar(n, c.Variables[n])
		if err != nil {
			errs = append(errs, fmt.Errorf("variables.%s: %w", n, err))
		}
		e.Vars = append(e.Vars, v)
	}
	if e.Input != nil {
		names = e.Input.Properties()
		for _, n := range names {
			e.Vars = append(e.Vars, Var{Name: n, Type: varJSON})
		}
	}
	e.Messages = len(e.Vars) == 0 && e.Input == nil
	index := func(name string) (int, bool) {
		i := sort.SearchStrings(names, name)
		return i, i < len(names) && names[i] == name
	}
	before := len(errs)
	if e.System, err = parseTemplate(c.System, index); err != nil {
		errs = append(errs, fmt.Errorf("system: %w", err))
	}
	userIndex := index
	if e.Messages {
		userIndex = func(name string) (int, bool) { return 0, name == config.InputVar }
	}
	if e.Template, err = parseTemplate(c.Template, userIndex); err != nil {
		errs = append(errs, fmt.Errorf("template: %w", err))
	} else if e.Messages && !e.Template.Empty() && !e.Template.Uses(0) {
		errs = append(errs, errors.New("template: without variables it must contain {{ input }}"))
	}
	if !e.Messages && e.Template.Empty() {
		errs = append(errs, errors.New("template: endpoints with variables need a template for the user message"))
	}
	if len(errs) == before && !e.Messages && e.Input == nil {
		for i, n := range names {
			if !e.System.Uses(i) && !e.Template.Uses(i) {
				errs = append(errs, fmt.Errorf("variables.%s: used in neither system nor template", n))
			}
		}
	}
	if len(errs) == 0 {
		if err := e.compileRoutes(c.Routes); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("endpoints.%s: %w", slug, errors.Join(errs...))
	}
	return e, nil
}

// InputError lists every problem with a request's variables.
type InputError struct{ Problems []string }

func (e *InputError) Error() string { return "invalid variables: " + strings.Join(e.Problems, "; ") }

// Values checks a {"name": value, …} object and returns the values in
// Vars order. Unknown names, missing required values and type errors
// are all reported at once.
func (e *Endpoint) Values(obj []byte) ([]string, error) {
	if e.Input != nil {
		return e.schemaValues(obj)
	}
	vals := make([]string, len(e.Vars))
	seen := make([]bool, len(e.Vars))
	var problems, unknown []string
	if len(bytes.TrimSpace(obj)) > 0 {
		err := jsonsniff.Members(obj, func(key []byte, f jsonsniff.Field) error {
			i := e.index(key)
			if i < 0 {
				unknown = append(unknown, string(key)+" is not a variable of this endpoint")
				return nil
			}
			seen[i] = string(f.Raw(obj)) != "null" // last occurrence wins
			if !seen[i] {
				return nil
			}
			v := &e.Vars[i]
			s, err := v.Coerce(f.Raw(obj))
			vals[i] = s
			if err != nil {
				problems = append(problems, v.Name+" "+err.Error())
				seen[i] = true
			}
			return nil
		})
		if err != nil {
			return nil, &InputError{Problems: []string{"variables must be a JSON object"}}
		}
	}
	for i := range e.Vars {
		v := &e.Vars[i]
		switch {
		case !seen[i] && v.HasDefault:
			vals[i] = v.Default
		case v.Required && vals[i] == "" && !hasProblem(problems, v.Name):
			problems = append(problems, v.Name+" is required")
		}
	}
	if len(problems)+len(unknown) > 0 {
		sort.Strings(problems)
		sort.Strings(unknown)
		return nil, &InputError{Problems: append(problems, unknown...)}
	}
	return vals, nil
}

// index finds a variable by name; Vars is sorted.
func (e *Endpoint) index(name []byte) int {
	i := sort.Search(len(e.Vars), func(i int) bool { return e.Vars[i].Name >= string(name) })
	if i < len(e.Vars) && e.Vars[i].Name == string(name) {
		return i
	}
	return -1
}

func hasProblem(problems []string, name string) bool {
	for _, p := range problems {
		if strings.HasPrefix(p, name+" ") {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
