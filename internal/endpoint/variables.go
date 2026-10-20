// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

var varNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// Var is a compiled endpoint variable.
type Var struct {
	Name     string
	Type     config.VarType
	Required bool
	// Default is the rendered default; HasDefault tells "" apart.
	Default    string
	HasDefault bool
	maxLen     int
	min, max   *float64
	pattern    *regexp.Regexp
	values     []string
}

func compileVar(name string, c config.Variable) (Var, error) {
	v := Var{Name: name, Type: c.Type, maxLen: c.MaxLength, min: c.Min, max: c.Max, values: c.Values}
	if v.Type == "" {
		v.Type = config.VarString
	}
	if c.Pattern != "" {
		re, err := regexp.Compile(c.Pattern)
		if err != nil {
			return v, fmt.Errorf("pattern: %w", err)
		}
		v.pattern = re
	}
	v.Required = c.Default == nil
	if c.Required != nil {
		v.Required = *c.Required
	}
	if c.Default != nil {
		raw, err := json.Marshal(c.Default)
		if err != nil {
			return v, fmt.Errorf("default: %w", err)
		}
		if v.Default, err = v.Coerce(raw); err != nil {
			return v, fmt.Errorf("default: %w", err)
		}
		v.HasDefault = true
	}
	return v, nil
}

// Coerce checks one JSON value against the variable and returns its
// text form. Numbers and booleans may also arrive as strings ("3",
// "yes"), as form posts and spreadsheets send them.
func (v *Var) Coerce(raw []byte) (string, error) {
	s, str := jsonsniff.Field{End: len(raw), Found: true}.String(raw)
	switch v.Type {
	case config.VarString, config.VarText, config.VarEnum, config.VarDate:
		if !str {
			return "", fmt.Errorf("must be a string")
		}
		return v.checkString(s)
	case config.VarInt, config.VarFloat:
		if !str {
			s = string(raw)
		}
		return v.checkNumber(strings.TrimSpace(s))
	case config.VarBool:
		if !str {
			s = string(raw)
		}
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true", "1", "yes", "on":
			return "true", nil
		case "false", "0", "no", "off":
			return "false", nil
		}
		return "", fmt.Errorf("must be true or false")
	}
	return "", fmt.Errorf("unknown type %q", v.Type)
}

func (v *Var) checkString(s string) (string, error) {
	switch {
	case !utf8.ValidString(s):
		return "", fmt.Errorf("must be valid UTF-8")
	case v.Type == config.VarString && strings.ContainsAny(s, "\r\n"):
		return "", fmt.Errorf("must be a single line (use type text for more)")
	case v.maxLen > 0 && utf8.RuneCountInString(s) > v.maxLen:
		return "", fmt.Errorf("is longer than %d characters", v.maxLen)
	case v.Type == config.VarEnum && !slices.Contains(v.values, s):
		return "", fmt.Errorf("must be one of %s", strings.Join(v.values, ", "))
	case v.Type == config.VarDate && !isDate(s):
		return "", fmt.Errorf("must be a date (2026-10-20) or an RFC 3339 time")
	case v.pattern != nil && !v.pattern.MatchString(s):
		return "", fmt.Errorf("does not match the pattern %s", v.pattern)
	}
	return s, nil
}

func (v *Var) checkNumber(s string) (string, error) {
	var f float64
	if v.Type == config.VarInt {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return "", fmt.Errorf("must be a whole number")
		}
		s, f = strconv.FormatInt(n, 10), float64(n)
	} else {
		var err error
		f, err = strconv.ParseFloat(s, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return "", fmt.Errorf("must be a number")
		}
		s = strconv.FormatFloat(f, 'g', -1, 64)
	}
	if v.min != nil && f < *v.min {
		return "", fmt.Errorf("must be at least %g", *v.min)
	}
	if v.max != nil && f > *v.max {
		return "", fmt.Errorf("must be at most %g", *v.max)
	}
	return s, nil
}

func isDate(s string) bool {
	if _, err := time.Parse(time.DateOnly, s); err == nil {
		return true
	}
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}
