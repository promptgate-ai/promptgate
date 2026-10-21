// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// advancedKeys are edited as YAML below the form; the form has fields
// for all other keys of an endpoint.
var advancedKeys = []string{"params", "client_params", "input_schema", "output_schema", "output_retries", "routes", "sessions", "cache", "mcp"}

// varTypes offered in the form.
var varTypes = []string{"string", "text", "int", "float", "bool", "date", "enum"}

// epForm is the endpoint editor's data.
type epForm struct {
	New                                        bool
	Name, Description, Model, System, Template string
	Stream                                     string // "", "on", "off"
	Disabled                                   bool
	Vars                                       []varForm
	Advanced                                   string
	Base, File                                 string
	Inline                                     bool
	Error                                      string
	Valid                                      bool
	Diff                                       []textdiff.Line
	Removed, Added                             int
	Models, Types                              []string
}

// varForm is one row of the variables table.
type varForm struct {
	Name, Type, Required, Default, Values, MaxLength, Min, Max, Pattern, Description string
}

// formFromConfig fills the editor from an endpoint's definition; the
// advanced part is taken from the file as written, comments included.
func formFromConfig(name string, c config.Endpoint, defNode *yaml.Node) epForm {
	f := epForm{Name: name, Description: c.Description, Model: c.Model, System: c.System, Template: c.Template, Disabled: c.Disabled}
	if c.Stream != nil {
		f.Stream = map[bool]string{true: "on", false: "off"}[*c.Stream]
	}
	names := make([]string, 0, len(c.Variables))
	for n := range c.Variables {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		v := c.Variables[n]
		row := varForm{Name: n, Type: string(v.Type), Description: v.Description, Pattern: v.Pattern, Values: strings.Join(v.Values, ", ")}
		if v.Required != nil {
			row.Required = map[bool]string{true: "yes", false: "no"}[*v.Required]
		}
		if v.Default != nil {
			row.Default = fmt.Sprint(v.Default)
		}
		if v.MaxLength > 0 {
			row.MaxLength = strconv.Itoa(v.MaxLength)
		}
		if v.Min != nil {
			row.Min = strconv.FormatFloat(*v.Min, 'g', -1, 64)
		}
		if v.Max != nil {
			row.Max = strconv.FormatFloat(*v.Max, 'g', -1, 64)
		}
		f.Vars = append(f.Vars, row)
	}
	if defNode != nil && defNode.Kind == yaml.MappingNode {
		adv := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for i := 0; i+1 < len(defNode.Content); i += 2 {
			if slices.Contains(advancedKeys, defNode.Content[i].Value) {
				adv.Content = append(adv.Content, defNode.Content[i], defNode.Content[i+1])
			}
		}
		if len(adv.Content) > 0 {
			out, _ := yaml.Marshal(adv)
			f.Advanced = string(out)
		}
	}
	return f
}

// parseForm reads the posted editor.
func parseForm(v url.Values) epForm {
	text := func(k string) string { return strings.ReplaceAll(v.Get(k), "\r\n", "\n") }
	f := epForm{Name: strings.TrimSpace(v.Get("name")), Description: strings.TrimSpace(v.Get("description")),
		Model: strings.TrimSpace(v.Get("model")), System: text("system"), Template: text("template"),
		Stream: v.Get("stream"), Disabled: v.Get("disabled") == "on", Advanced: text("advanced"), Base: v.Get("base")}
	col := func(k string, i int) string {
		if vals := v["var_"+k]; i < len(vals) {
			return strings.TrimSpace(vals[i])
		}
		return ""
	}
	for i := range v["var_name"] {
		row := varForm{Name: col("name", i), Type: col("type", i), Required: col("required", i), Default: col("default", i),
			Values: col("values", i), MaxLength: col("max_length", i), Min: col("min", i), Max: col("max", i),
			Pattern: col("pattern", i), Description: col("description", i)}
		if row != (varForm{Type: row.Type}) { // skip rows left empty
			f.Vars = append(f.Vars, row)
		}
	}
	return f
}

// mapping builds the endpoint's YAML from the form: the fields in a
// fixed order, the advanced YAML merged in.
func (f epForm) mapping() (*yaml.Node, error) {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	add := func(k string, v any) error {
		n, err := configedit.Node(v)
		if err != nil {
			return err
		}
		if s, ok := v.(string); ok && strings.Contains(s, "\n") {
			n.Style = yaml.LiteralStyle
		}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, n)
		return nil
	}
	adv := map[string]*yaml.Node{}
	if strings.TrimSpace(f.Advanced) != "" {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(f.Advanced), &doc); err != nil {
			return nil, fmt.Errorf("other settings: %w", err)
		}
		if len(doc.Content) > 0 {
			a := doc.Content[0]
			if a.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("other settings must be keys with values")
			}
			for i := 0; i+1 < len(a.Content); i += 2 {
				k := a.Content[i].Value
				if !slices.Contains(advancedKeys, k) {
					return nil, fmt.Errorf("other settings: %q is not one of %s — the form has a field for the rest", k, strings.Join(advancedKeys, ", "))
				}
				adv[k] = a.Content[i+1]
			}
		}
	}
	vars, err := f.variables()
	if err != nil {
		return nil, err
	}
	for _, step := range []struct {
		key string
		v   any
		set bool
	}{
		{"description", f.Description, f.Description != ""},
		{"model", f.Model, true},
		{"system", f.System, f.System != ""},
		{"template", f.Template, f.Template != ""},
		{"variables", vars, len(vars) > 0},
		{"stream", f.Stream == "on", f.Stream != ""},
		{"disabled", true, f.Disabled},
	} {
		if step.set {
			if err := add(step.key, step.v); err != nil {
				return nil, err
			}
		}
	}
	for _, k := range advancedKeys {
		if n, ok := adv[k]; ok {
			m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, n)
		}
	}
	return m, nil
}

// variables turns the table into the variables mapping.
func (f epForm) variables() (map[string]config.Variable, error) {
	out := map[string]config.Variable{}
	for i, r := range f.Vars {
		if r.Name == "" {
			return nil, fmt.Errorf("variable %d has no name", i+1)
		}
		if _, dup := out[r.Name]; dup {
			return nil, fmt.Errorf("variable %s is listed twice", r.Name)
		}
		v := config.Variable{Description: r.Description, Pattern: r.Pattern}
		if r.Type != "" && r.Type != "string" {
			v.Type = config.VarType(r.Type)
		}
		if r.Required != "" {
			b := r.Required == "yes"
			v.Required = &b
		}
		if r.Default != "" {
			v.Default = typedDefault(r.Type, r.Default)
		}
		if r.Values != "" {
			for _, s := range strings.Split(r.Values, ",") {
				if s = strings.TrimSpace(s); s != "" {
					v.Values = append(v.Values, s)
				}
			}
		}
		var err error
		if r.MaxLength != "" {
			if v.MaxLength, err = strconv.Atoi(r.MaxLength); err != nil {
				return nil, fmt.Errorf("variable %s: max length %q is not a number", r.Name, r.MaxLength)
			}
		}
		for _, b := range []struct {
			s   string
			dst **float64
		}{{r.Min, &v.Min}, {r.Max, &v.Max}} {
			if b.s != "" {
				x, err := strconv.ParseFloat(b.s, 64)
				if err != nil {
					return nil, fmt.Errorf("variable %s: %q is not a number", r.Name, b.s)
				}
				*b.dst = &x
			}
		}
		out[r.Name] = v
	}
	return out, nil
}

// typedDefault keeps a default's type, so 3 stays a number in the YAML.
func typedDefault(typ, s string) any {
	switch typ {
	case "int":
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	case "float":
		if x, err := strconv.ParseFloat(s, 64); err == nil {
			return x
		}
	case "bool":
		if b, err := strconv.ParseBool(s); err == nil {
			return b
		}
	}
	return s
}
