// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/endpoint"
)

// sampleValue turns a typed form value into its JSON value.
func sampleValue(v varRow) any {
	switch v.Type {
	case "int":
		if n, err := strconv.ParseInt(v.Value, 10, 64); err == nil {
			return n
		}
	case "float":
		if f, err := strconv.ParseFloat(v.Value, 64); err == nil {
			return f
		}
	case "bool":
		if b, err := strconv.ParseBool(v.Value); err == nil {
			return b
		}
	}
	if v.Value == "" {
		return nil
	}
	return v.Value
}

func (u *UI) preview(e *endpoint.Endpoint, q url.Values, vars []varRow) preview {
	p := preview{Asked: q.Get("preview") != "", Input: q.Get("input"), JSON: q.Get("json"), Messages: e.Messages, Schema: e.Input != nil}
	if !p.Asked {
		return p
	}
	var vals []string
	var err error
	switch {
	case e.Messages:
		p.System, p.User = e.System.Render(nil), p.Input
		if !e.Template.Empty() {
			p.User = e.Template.Render([]string{p.Input})
		}
		return p
	case e.Input != nil:
		vals, err = e.Values([]byte(p.JSON))
	default:
		obj := map[string]any{}
		for _, v := range vars {
			if x := sampleValue(v); x != nil {
				obj[v.Name] = x
			}
		}
		b, _ := json.Marshal(obj)
		vals, err = e.Values(b)
	}
	var in *endpoint.InputError
	if errors.As(err, &in) {
		p.Problems = in.Problems
		return p
	}
	if err != nil {
		p.Problems = []string{err.Error()}
		return p
	}
	p.System, p.User = e.System.Render(vals), e.Template.Render(vals)
	return p
}
