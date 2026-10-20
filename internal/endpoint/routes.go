// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// Rule is a compiled route: conditions, then what changes.
type Rule struct {
	Name   string
	Model  string  // "" keeps the endpoint's
	Params []Param // set over the endpoint's
	when   config.RouteWhen
	vars   []varMatch
	days   uint8 // bit per weekday (Sunday = 0); 0 = any day
	window *[2]int
}

type varMatch struct {
	index int
	eq    *string
	in    []string
	re    *regexp.Regexp
}

// RouteInput is what route conditions look at. The functions are only
// called when a rule asks, so unused conditions cost nothing.
type RouteInput struct {
	Now         time.Time
	Stream      bool
	Key, User   string
	Values      []string // variable values, in Vars order
	InputTokens func() int
	Messages    func() int
	// SpendPct is the endpoint's monthly spend in % of its monthly
	// budget; ok is false without one.
	SpendPct func() (pct float64, ok bool)
}

func (e *Endpoint) compileRoutes(routes []config.Route) error {
	for _, r := range routes {
		rule := Rule{Name: r.Name, Model: r.Use.Model, when: r.When}
		for _, k := range sortedKeys(r.Use.Params) {
			raw, err := json.Marshal(r.Use.Params[k])
			if err != nil {
				return fmt.Errorf("routes.%s.use.params.%s: %w", r.Name, k, err)
			}
			rule.Params = append(rule.Params, Param{Key: k, Raw: raw})
		}
		for _, name := range sortedKeys(r.When.Vars) {
			i := e.varIndex(name)
			if i < 0 {
				return fmt.Errorf("routes.%s.when.vars.%s: not a variable of this endpoint", r.Name, name)
			}
			m := r.When.Vars[name]
			vm := varMatch{index: i, eq: m.Eq, in: m.In}
			if m.Matches != "" {
				vm.re = regexp.MustCompile(m.Matches) // checked by config validation
			}
			rule.vars = append(rule.vars, vm)
		}
		for _, d := range r.When.Weekdays {
			rule.days |= 1 << slices.Index(config.Weekdays, d)
		}
		if t := r.When.TimeOfDay; t != nil {
			from, to := t.Minutes()
			rule.window = &[2]int{from, to}
		}
		e.Rules = append(e.Rules, rule)
	}
	return nil
}

func (e *Endpoint) varIndex(name string) int {
	for i, v := range e.Vars {
		if v.Name == name {
			return i
		}
	}
	return -1
}

// Route returns the first rule whose conditions all hold, or nil.
func (e *Endpoint) Route(in RouteInput) *Rule {
	now := in.Now.In(e.loc)
	for i := range e.Rules {
		if r := &e.Rules[i]; r.holds(in, now) {
			return r
		}
	}
	return nil
}

func (r *Rule) holds(in RouteInput, now time.Time) bool {
	w := r.when
	if w.Stream != nil && *w.Stream != in.Stream ||
		len(w.Keys) > 0 && !slices.Contains(w.Keys, in.Key) ||
		len(w.Users) > 0 && !slices.Contains(w.Users, in.User) ||
		r.days != 0 && r.days&(1<<now.Weekday()) == 0 ||
		r.window != nil && !inWindow(now, r.window) {
		return false
	}
	for _, m := range r.vars {
		v := in.Values[m.index]
		if m.eq != nil && v != *m.eq || m.in != nil && !slices.Contains(m.in, v) || m.re != nil && !m.re.MatchString(v) {
			return false
		}
	}
	if w.InputTokens != nil && !w.InputTokens.Holds(float64(in.InputTokens())) ||
		w.Messages != nil && !w.Messages.Holds(float64(in.Messages())) {
		return false
	}
	if w.MonthlySpendPct != nil {
		pct, ok := in.SpendPct()
		if !ok || !w.MonthlySpendPct.Holds(pct) {
			return false
		}
	}
	return true
}

// inWindow reports whether now falls in [from, to); a window ending
// before it starts wraps past midnight.
func inWindow(now time.Time, w *[2]int) bool {
	m := now.Hour()*60 + now.Minute()
	if w[0] <= w[1] {
		return m >= w[0] && m < w[1]
	}
	return m >= w[0] || m < w[1]
}
