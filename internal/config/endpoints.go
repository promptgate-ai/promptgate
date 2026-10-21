// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// DefaultEndpointsDir resolves to endpoints/ next to the config file.
const DefaultEndpointsDir = "default"

// Endpoint is a named prompt on the AI Gateway: the operator owns the
// prompt, model and parameters, clients send variables or messages.
type Endpoint struct {
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	// Model is an alias, "provider:model" or a model of the default
	// provider, as everywhere else.
	Model string `yaml:"model" json:"model"`
	// Params are request fields such as temperature or max_tokens.
	Params map[string]any `yaml:"params,omitempty" json:"params,omitempty"`
	// ClientParams lists the params a client may set itself; all others
	// are the endpoint's.
	ClientParams []string `yaml:"client_params,omitempty" json:"client_params,omitempty"`
	// System is the system prompt; it may use {{ variables }}.
	System string `yaml:"system,omitempty" json:"system,omitempty"`
	// Template becomes the user message. With variables it uses them;
	// without, {{ input }} wraps each user message the client sends.
	Template string `yaml:"template,omitempty" json:"template,omitempty"`
	// Variables are typed inputs; clients send them as {"variables": {…}}.
	Variables map[string]Variable `yaml:"variables,omitempty" json:"variables,omitempty"`
	// InputSchema is a JSON Schema for the variables object, instead of
	// Variables: inline, or the path of a JSON or YAML file relative to
	// the config file. Its top-level properties are the placeholders.
	InputSchema any `yaml:"input_schema,omitempty" json:"input_schema,omitempty"`
	// OutputSchema is a JSON Schema the answer must match (inline or a
	// file path); a mismatch is a 502 unless a retry fixes it.
	OutputSchema any `yaml:"output_schema,omitempty" json:"output_schema,omitempty"`
	// OutputRetries asks the model again after a mismatch (0–3).
	OutputRetries int `yaml:"output_retries,omitempty" json:"output_retries,omitempty"`
	// Stream allows streamed answers (default true; false with an
	// output_schema, whose answer is checked as a whole).
	Stream *bool `yaml:"stream,omitempty" json:"stream,omitempty"`
	// Routes send the request to another model when their conditions
	// hold; the first matching route wins.
	Routes []Route `yaml:"routes,omitempty" json:"routes,omitempty"`
	// Sessions keeps the conversation between requests; off when nil.
	Sessions *EndpointSessions `yaml:"sessions,omitempty" json:"sessions,omitempty"`
	// Cache reuses answers to identical requests; off when nil.
	Cache *EndpointCache `yaml:"cache,omitempty" json:"cache,omitempty"`
	// Disabled answers 404 without removing the endpoint.
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`
	// MCP false keeps the endpoint off the MCP gateway's tools.
	MCP *bool `yaml:"mcp,omitempty" json:"mcp,omitempty"`
}

// AsTool reports whether the MCP gateway serves the endpoint as a tool
// (mcp.endpoints decides for all of them).
func (e Endpoint) AsTool() bool { return !e.Disabled && (e.MCP == nil || *e.MCP) }

// VarType is the type of an endpoint variable.
type VarType string

// Variable types. String is one line; text may span lines.
const (
	VarString VarType = "string"
	VarText   VarType = "text"
	VarInt    VarType = "int"
	VarFloat  VarType = "float"
	VarBool   VarType = "bool"
	VarDate   VarType = "date"
	VarEnum   VarType = "enum"
)

var varTypes = []VarType{VarString, VarText, VarInt, VarFloat, VarBool, VarDate, VarEnum}

// Variable is one typed endpoint input.
type Variable struct {
	Type        VarType `yaml:"type,omitempty" json:"type,omitempty"` // default string
	Description string  `yaml:"description,omitempty" json:"description,omitempty"`
	// Required defaults to true unless a Default is set.
	Required *bool `yaml:"required,omitempty" json:"required,omitempty"`
	Default  any   `yaml:"default,omitempty" json:"default,omitempty"`
	// MaxLength caps string and text values, in characters.
	MaxLength int      `yaml:"max_length,omitempty" json:"max_length,omitempty"`
	Min       *float64 `yaml:"min,omitempty" json:"min,omitempty"`
	Max       *float64 `yaml:"max,omitempty" json:"max,omitempty"`
	// Pattern is a regular expression (RE2) string values must match.
	Pattern string `yaml:"pattern,omitempty" json:"pattern,omitempty"`
	// Values are the allowed values of an enum.
	Values []string `yaml:"values,omitempty" json:"values,omitempty"`
}

// InputVar is the placeholder for client messages in a template.
const InputVar = "input"

var (
	slugRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	varNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

// ValidSlug reports whether s can name an endpoint: lowercase letters,
// digits, '-' and '_', at most 64 characters — it is part of URLs.
func ValidSlug(s string) bool { return slugRE.MatchString(s) }

// validate checks the structure; templates are compiled (and their
// placeholders checked) by the endpoint package.
func (e *Endpoint) validate() []error {
	var errs []error
	if e.Model == "" {
		errs = append(errs, errors.New("model is required"))
	}
	for p := range e.Params {
		if reservedParams[p] {
			errs = append(errs, fmt.Errorf("params: %q is set by the endpoint, not by params", p))
		}
	}
	for _, p := range e.ClientParams {
		if reservedParams[p] {
			errs = append(errs, fmt.Errorf("client_params: %q cannot be left to clients", p))
		}
	}
	if e.InputSchema != nil && len(e.Variables) > 0 {
		errs = append(errs, errors.New("input_schema and variables are alternatives; use one"))
	}
	if e.OutputRetries < 0 || e.OutputRetries > 3 {
		errs = append(errs, errors.New("output_retries must be between 0 and 3"))
	}
	if e.OutputRetries > 0 && e.OutputSchema == nil {
		errs = append(errs, errors.New("output_retries needs an output_schema"))
	}
	if e.OutputSchema != nil && e.Stream != nil && *e.Stream {
		errs = append(errs, errors.New("stream: an answer checked against output_schema can't be streamed"))
	}
	errs = append(errs, validateRoutes(e.Routes)...)
	if e.Sessions != nil {
		if err := e.Sessions.validate(); err != nil {
			errs = append(errs, err)
		}
	}
	if e.Cache != nil {
		if err := e.Cache.validate(e.Sessions != nil); err != nil {
			errs = append(errs, err)
		}
	}
	for _, name := range sortedKeys(e.Variables) {
		if err := e.Variables[name].validate(name); err != nil {
			errs = append(errs, fmt.Errorf("variables.%s: %w", name, err))
		}
	}
	return errs
}

func (v Variable) validate(name string) error {
	switch {
	case !varNameRE.MatchString(name):
		return errors.New("name must be a letter or '_' followed by letters, digits or '_'")
	case name == InputVar:
		return fmt.Errorf("%q is reserved for client messages", InputVar)
	case v.Type != "" && !slices.Contains(varTypes, v.Type):
		return fmt.Errorf("type %q is not one of string, text, int, float, bool, date, enum", v.Type)
	case v.Type == VarEnum && len(v.Values) == 0:
		return errors.New("an enum needs values")
	case v.Type != VarEnum && len(v.Values) > 0:
		return errors.New("values only apply to enums")
	case v.MaxLength < 0:
		return errors.New("max_length must not be negative")
	case v.Min != nil && v.Max != nil && *v.Min > *v.Max:
		return errors.New("min is greater than max")
	}
	return nil
}

func (c *Config) validateEndpoints() []error {
	var errs []error
	for _, slug := range sortedKeys(c.Endpoints) {
		if !ValidSlug(slug) {
			errs = append(errs, fmt.Errorf("endpoints.%s: name must be lowercase letters, digits, '-' or '_' (max 64)", slug))
		}
		ep := c.Endpoints[slug]
		for _, err := range ep.validate() {
			errs = append(errs, fmt.Errorf("endpoints.%s: %w", slug, err))
		}
	}
	for i, k := range c.Keys {
		for _, name := range k.Endpoints {
			if _, ok := c.Endpoints[name]; !ok {
				errs = append(errs, fmt.Errorf("keys[%d] (%s): endpoints: unknown endpoint %q", i, k.Name, name))
			}
		}
	}
	return errs
}
