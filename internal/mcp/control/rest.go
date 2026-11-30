// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
)

// ErrArgs marks a call with arguments the tool refuses: the caller's
// mistake, not the gateway's.
var ErrArgs = errors.New("invalid arguments")

type argError struct{ error }

func (argError) Is(target error) bool { return target == ErrArgs }

// ErrUnavailable marks a tool the gateway can't run as configured, e.g.
// one that reads the request log while logging.store is off.
var ErrUnavailable = errors.New("unavailable")

type unavailable struct{ error }

func (unavailable) Is(target error) bool { return target == ErrUnavailable }

// ErrNotFound marks a change to something that doesn't exist (a key, an
// endpoint, a limit); ErrConflict one that collides with the current
// state — a name already taken, or files changed meanwhile.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
	// ErrSaved: the change is saved, but something after it failed —
	// the audit trail, or loading it.
	ErrSaved = errors.New("saved with a problem")
)

type notFound struct{ error }

func (notFound) Is(target error) bool { return target == ErrNotFound }

type conflict struct{ error }

func (conflict) Is(target error) bool { return target == ErrConflict }

type saved struct{ error }

func (saved) Is(target error) bool { return target == ErrSaved }

// ReadTools names the tools that only read, sorted: the resources of the
// Management API.
func ReadTools() []string {
	var names []string
	for n, t := range all {
		if !t.write {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// Read runs a read tool with arguments from a URL query, typed by the
// tool's schema: the Management API's GET. Unknown tools and write
// tools are errUnknown (IsUnknown).
func (c *Control) Read(ctx context.Context, who Caller, name string, q url.Values) (any, error) {
	t, ok := all[name]
	if !ok || t.write {
		return nil, errUnknown
	}
	if err := c.available(t); err != nil {
		return nil, unavailable{err}
	}
	args, err := queryArgs(t.schema, q)
	if err != nil {
		return nil, err
	}
	return t.run(ctx, c, who, args)
}

// WriteTools names the tools that change something, sorted: the
// actions of the Management API.
func WriteTools() []string {
	var names []string
	for n, t := range all {
		if t.write {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// Act runs a write tool with a JSON object of arguments: the Management
// API's POST. The caller must be allowed to write; unknown tools and
// read tools are errUnknown.
func (c *Control) Act(ctx context.Context, who Caller, name string, args jsontext.Value) (any, error) {
	t, ok := all[name]
	if !ok || !t.write {
		return nil, errUnknown
	}
	if err := c.available(t); err != nil {
		return nil, unavailable{err}
	}
	if len(args) == 0 {
		args = jsontext.Value("{}")
	}
	return t.run(ctx, c, who, args)
}

// queryArgs turns ?since=1h&limit=50 into {"since":"1h","limit":50}.
func queryArgs(schema string, q url.Values) (jsontext.Value, error) {
	var s struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(schema), &s); err != nil {
		return nil, err
	}
	args := map[string]any{}
	for name, vs := range q {
		p, ok := s.Properties[name]
		switch {
		case !ok:
			return nil, argError{fmt.Errorf("unknown parameter %q", name)}
		case len(vs) != 1:
			return nil, argError{fmt.Errorf("parameter %q given %d times", name, len(vs))}
		case p.Type == "integer":
			n, err := strconv.ParseInt(vs[0], 10, 64)
			if err != nil {
				return nil, argError{fmt.Errorf("parameter %q: %q is not a whole number", name, vs[0])}
			}
			args[name] = n
		default:
			args[name] = vs[0]
		}
	}
	return json.Marshal(args, json.Deterministic(true))
}

// Def describes a tool for the Management API's OpenAPI document.
type Def struct {
	Name, Description string
	Write             bool
	Schema            jsontext.Value // the arguments, JSON Schema
	Output            jsontext.Value // the result, JSON Schema
}

// Defs lists every tool, sorted by name.
func Defs() []Def {
	out := make([]Def, 0, len(all))
	for _, n := range append(ReadTools(), WriteTools()...) {
		t := all[n]
		out = append(out, Def{n, t.desc, t.write, jsontext.Value(t.schema), jsontext.Value(outputs[n])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
