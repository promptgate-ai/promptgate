// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
)

// Route sends an endpoint's request elsewhere when its conditions hold.
// Routes are tried in order; the first whose conditions all hold wins.
type Route struct {
	Name string    `yaml:"name" json:"name"`
	When RouteWhen `yaml:"when,omitempty" json:"when,omitempty"`
	Use  RouteUse  `yaml:"use" json:"use"`
}

// RouteWhen are a route's conditions; all set ones must hold, none set
// always holds.
type RouteWhen struct {
	// InputTokens is the prompt size, estimated as characters / 4.
	InputTokens *Compare `yaml:"input_tokens,omitempty" json:"input_tokens,omitempty"`
	// Messages is the number of messages sent upstream.
	Messages *Compare `yaml:"messages,omitempty" json:"messages,omitempty"`
	// MonthlySpendPct is the endpoint's spend this month as a percentage
	// of its monthly budget; it never holds without such a budget.
	MonthlySpendPct *Compare `yaml:"monthly_spend_pct,omitempty" json:"monthly_spend_pct,omitempty"`
	Stream          *bool    `yaml:"stream,omitempty" json:"stream,omitempty"`
	// TimeOfDay is {between: ["22:00", "06:00"]} in budgets.timezone;
	// a window past midnight wraps.
	TimeOfDay *TimeOfDay `yaml:"time_of_day,omitempty" json:"time_of_day,omitempty"`
	// Weekdays are mon … sun, in budgets.timezone.
	Weekdays []string `yaml:"weekdays,omitempty" json:"weekdays,omitempty"`
	Keys     []string `yaml:"keys,omitempty" json:"keys,omitempty"`
	// Users are end user ids as clients send them.
	Users []string `yaml:"users,omitempty" json:"users,omitempty"`
	// Vars match variable values as inserted into the prompt.
	Vars map[string]Match `yaml:"vars,omitempty" json:"vars,omitempty"`
}

// Compare holds when a number is above/below the set bounds.
type Compare struct {
	Gt  *float64 `yaml:"gt,omitempty" json:"gt,omitempty"`
	Gte *float64 `yaml:"gte,omitempty" json:"gte,omitempty"`
	Lt  *float64 `yaml:"lt,omitempty" json:"lt,omitempty"`
	Lte *float64 `yaml:"lte,omitempty" json:"lte,omitempty"`
	Eq  *float64 `yaml:"eq,omitempty" json:"eq,omitempty"`
}

// Holds reports whether v satisfies every bound set.
func (c Compare) Holds(v float64) bool {
	return (c.Gt == nil || v > *c.Gt) && (c.Gte == nil || v >= *c.Gte) && (c.Lt == nil || v < *c.Lt) &&
		(c.Lte == nil || v <= *c.Lte) && (c.Eq == nil || v == *c.Eq)
}

func (c Compare) empty() bool { return c == Compare{} }

// TimeOfDay is a daily window, "HH:MM" to "HH:MM" (end exclusive).
type TimeOfDay struct {
	Between []string `yaml:"between" json:"between"`
}

// Match tests a text value: equal to Eq, one of In, or matching the
// regular expression Matches (RE2).
type Match struct {
	Eq      *string  `yaml:"eq,omitempty" json:"eq,omitempty"`
	In      []string `yaml:"in,omitempty" json:"in,omitempty"`
	Matches string   `yaml:"matches,omitempty" json:"matches,omitempty"`
}

// RouteUse is what a matching route changes: the model, and params set
// over the endpoint's own.
type RouteUse struct {
	Model  string         `yaml:"model,omitempty" json:"model,omitempty"`
	Params map[string]any `yaml:"params,omitempty" json:"params,omitempty"`
}

// Weekdays as written in routes.
var Weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func validateRoutes(routes []Route) []error {
	var errs []error
	seen := map[string]bool{}
	for i, r := range routes {
		at := fmt.Sprintf("routes[%d]", i)
		if r.Name != "" {
			at = "routes." + r.Name
		}
		bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(at+": "+format, args...)) }
		switch {
		case r.Name == "":
			bad("name is required")
		case seen[r.Name]:
			bad("duplicate name")
		}
		seen[r.Name] = true
		if r.Use.Model == "" && len(r.Use.Params) == 0 {
			bad("use needs a model or params")
		}
		for p := range r.Use.Params {
			if reservedParams[p] {
				bad("use.params: %q is set by the endpoint", p)
			}
		}
		w := r.When
		for _, c := range []struct {
			name string
			c    *Compare
		}{{"input_tokens", w.InputTokens}, {"messages", w.Messages}, {"monthly_spend_pct", w.MonthlySpendPct}} {
			if c.c != nil && c.c.empty() {
				bad("when.%s: set gt, gte, lt, lte or eq", c.name)
			}
		}
		if w.TimeOfDay != nil {
			if err := w.TimeOfDay.validate(); err != nil {
				bad("when.time_of_day: %v", err)
			}
		}
		for _, d := range w.Weekdays {
			if !slices.Contains(Weekdays, d) {
				bad("when.weekdays: %q is not one of mon, tue, wed, thu, fri, sat, sun", d)
			}
		}
		for _, name := range sortedKeys(w.Vars) {
			m := w.Vars[name] // names are checked against the endpoint when it compiles
			if n := btoi(m.Eq != nil) + btoi(len(m.In) > 0) + btoi(m.Matches != ""); n != 1 {
				bad("when.vars.%s: set exactly one of eq, in, matches", name)
			}
			if _, err := regexp.Compile(m.Matches); err != nil {
				bad("when.vars.%s.matches: %v", name, err)
			}
		}
	}
	return errs
}

func (t TimeOfDay) validate() error {
	if len(t.Between) != 2 {
		return errors.New(`between needs two times, e.g. ["08:00", "18:00"]`)
	}
	for _, s := range t.Between {
		if _, err := time.Parse("15:04", s); err != nil || len(s) != 5 {
			return fmt.Errorf("%q is not HH:MM", s)
		}
	}
	return nil
}

// Minutes returns the window as minutes after midnight.
func (t TimeOfDay) Minutes() (from, to int) {
	a, _ := time.Parse("15:04", t.Between[0])
	b, _ := time.Parse("15:04", t.Between[1])
	return a.Hour()*60 + a.Minute(), b.Hour()*60 + b.Minute()
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
