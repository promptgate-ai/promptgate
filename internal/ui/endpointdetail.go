// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// endpointPage is an endpoint's page.
type endpointPage struct {
	Name, Model, Version, Mode, Description, File string
	Disabled, Inline                              bool
	KPIs                                          []kpi
	Vars                                          []varRow
	Preview                                       preview
	Curl, CurlProxy                               string
	Versions                                      []versionRow
	Diff                                          []textdiff.Line
	DiffFrom                                      string
	Definition                                    string
	Notice                                        string
	Evals                                         evalView
}

type varRow struct{ Name, Type, Required, Default, Rules, Description, Value string }

type versionRow struct {
	Version, FirstSeen, Requests string
	Current                      bool
}

// preview is the prompt as an endpoint builds it from sample input.
type preview struct {
	Asked            bool
	Input, JSON      string // messages mode; input schema mode
	System, User     string
	Problems         []string
	Messages, Schema bool
}

func (u *UI) endpointDetail(w http.ResponseWriter, r *http.Request, s *session) {
	e, ok := u.lookupEndpoint(r)
	if !ok {
		u.notFound(w, r, s)
		return
	}
	p, err := u.endpointData(r, e)
	if err != nil {
		u.fail(w, "endpoint", err)
		return
	}
	u.render(w, r, s, http.StatusOK, "endpoint", page{Title: e.Slug, Active: "endpoints", Data: p})
}

func (u *UI) endpointData(r *http.Request, e *endpoint.Endpoint) (*endpointPage, error) {
	c := e.Config
	loc := u.locate(e.Slug)
	p := &endpointPage{Name: e.Slug, Model: c.Model, Version: e.Version, Mode: mode(e), Description: c.Description,
		Disabled: c.Disabled, File: loc.File, Inline: loc.Inline}
	stats, err := u.todayBy(r, "endpoint")
	if err != nil {
		return nil, err
	}
	st := stats[e.Slug]
	p.KPIs = []kpi{
		{Label: "Requests today", Value: count(st.Requests), Accent: true},
		{Label: "Failed", Value: count(st.Errors), Hint: percent(float64(st.Errors) / float64(max(1, st.Requests)))},
		{Label: "Latency p95", Value: millis(st.P95)},
		{Label: "Spend today", Value: usd(st.Cost)},
	}
	q := r.URL.Query()
	for _, v := range e.Vars {
		p.Vars = append(p.Vars, viewVar(v, c, q.Get("v."+v.Name)))
	}
	p.Preview = u.preview(e, q, p.Vars)
	p.Curl, p.CurlProxy = u.curl(e, p.Vars)
	if p.Versions, p.Diff, p.DiffFrom, err = u.versions(r, e, q.Get("diff")); err != nil {
		return nil, err
	}
	p.Definition = definition(loc)
	p.Evals = u.evalInfo(e.Slug)
	return p, nil
}

// viewVar describes a variable; value is a sample typed into the
// preview, the default when none was.
func viewVar(v endpoint.Var, c config.Endpoint, value string) varRow {
	row := varRow{Name: v.Name, Type: "json", Required: "—", Value: value}
	cv, ok := c.Variables[v.Name]
	if !ok {
		return row // a property of the input schema
	}
	row.Type, row.Description, row.Required = string(cv.Type), cv.Description, "yes"
	if row.Type == "" {
		row.Type = "string"
	}
	if cv.Default != nil {
		row.Default = fmt.Sprint(cv.Default)
		row.Required = "no"
	}
	if cv.Required != nil {
		row.Required = map[bool]string{true: "yes", false: "no"}[*cv.Required]
	}
	var rules []string
	if cv.MaxLength > 0 {
		rules = append(rules, fmt.Sprintf("at most %d characters", cv.MaxLength))
	}
	if cv.Min != nil {
		rules = append(rules, fmt.Sprintf("≥ %g", *cv.Min))
	}
	if cv.Max != nil {
		rules = append(rules, fmt.Sprintf("≤ %g", *cv.Max))
	}
	if cv.Pattern != "" {
		rules = append(rules, "matches "+cv.Pattern)
	}
	if len(cv.Values) > 0 {
		rules = append(rules, "one of "+strings.Join(cv.Values, ", "))
	}
	row.Rules = strings.Join(rules, " · ")
	if row.Value == "" {
		row.Value = row.Default
	}
	return row
}

// curl shows how to call the endpoint, both ways.
func (u *UI) curl(e *endpoint.Endpoint, vars []varRow) (gw, proxy string) {
	base := u.opts.GatewayURL
	mount := u.opts.Snapshot().Config.Surfaces.AIGateway.Mount
	var body string
	switch {
	case e.Messages || e.Input != nil:
		body = `{"messages": [{"role": "user", "content": "Hello"}]}`
	default:
		ex := map[string]any{}
		for _, v := range vars {
			ex[v.Name] = example(v)
		}
		b, _ := json.Marshal(map[string]any{"variables": ex})
		body = string(b)
	}
	gw = fmt.Sprintf("curl %s%s/%s \\\n  -H 'Authorization: Bearer $PROMPTGATE_KEY' \\\n  -H 'Content-Type: application/json' \\\n  -d '%s'", base, mount, e.Slug, body)
	proxy = fmt.Sprintf("client.chat.completions.create(\n    model=\"endpoint:%s\",\n    messages=[{\"role\": \"user\", \"content\": \"…\"}],\n)", e.Slug)
	return gw, proxy
}

func example(v varRow) any {
	switch v.Type {
	case "int":
		return 1
	case "float":
		return 0.5
	case "bool":
		return true
	case "date":
		return "2026-01-31"
	}
	if v.Default != "" {
		return v.Default
	}
	return "…"
}

// versions lists the endpoint's recorded versions and, when asked, the
// difference of one to the running version.
func (u *UI) versions(r *http.Request, e *endpoint.Endpoint, diff string) ([]versionRow, []textdiff.Line, string, error) {
	vs, err := u.opts.Requests.History(r.Context(), e.Slug)
	if err != nil {
		return nil, nil, "", err
	}
	var rows []versionRow
	var current, other []byte
	for _, v := range vs {
		rows = append(rows, versionRow{Version: v.Version, FirstSeen: since(v.FirstSeen, u.now()),
			Requests: count(v.Requests), Current: v.Version == e.Version})
		if v.Version == e.Version {
			current = v.Config
		}
		if v.Version == diff {
			other = v.Config
		}
	}
	if other == nil || diff == e.Version {
		return rows, nil, "", nil
	}
	if current == nil {
		current, _ = json.Marshal(e.Config)
	}
	return rows, textdiff.Lines(asYAML(other), asYAML(current)), diff, nil
}

// asYAML renders a definition stored as JSON as YAML lines.
func asYAML(def []byte) []string {
	var v any
	if json.Unmarshal(def, &v) != nil {
		return configedit.Lines(def)
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	_ = enc.Encode(v)
	return configedit.Lines(b.Bytes())
}

// definition is the endpoint as written in its file, comments included.
func definition(loc epLocation) string {
	f, err := configedit.Read(loc.File)
	if err != nil || f.Raw == nil {
		return ""
	}
	if !loc.Inline {
		return string(f.Raw)
	}
	d, err := configedit.Parse(f.Raw)
	if err != nil {
		return ""
	}
	n := d.Get(loc.Path...)
	if n == nil {
		return ""
	}
	out, err := yaml.Marshal(n)
	if err != nil {
		return ""
	}
	return string(out)
}
