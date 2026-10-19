// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// timeWindow admits requests during set hours only — "engineering keys
// work Mon–Fri 08:00–18:00". A window that ends before it starts runs
// past midnight; the hours after midnight belong to the day it began,
// so "fri 22:00–06:00" covers Saturday 02:00.
type timeWindow struct {
	Timezone string      `yaml:"timezone"` // IANA name; default the server's
	Windows  []windowDef `yaml:"windows"`

	loc  *time.Location
	wins []window7
	desc string
}

type windowDef struct {
	Days any    `yaml:"days"` // "mon-fri", [mon, wed], "weekdays"; default every day
	From string `yaml:"from"` // "08:00"
	To   string `yaml:"to"`   // "18:00", "24:00"
}

type window7 struct {
	days     [7]bool // by time.Weekday
	from, to int     // minutes since midnight
}

func newTimeWindow(settings map[string]any) (any, error) {
	t := &timeWindow{loc: time.Local}
	if err := guard.Decode(settings, t); err != nil {
		return nil, err
	}
	if t.Timezone != "" {
		loc, err := time.LoadLocation(t.Timezone)
		if err != nil {
			return nil, fmt.Errorf("unknown time zone %q", t.Timezone)
		}
		t.loc = loc
	}
	if len(t.Windows) == 0 {
		return nil, errors.New("set at least one window")
	}
	var desc []string
	for i, d := range t.Windows {
		w, err := d.parse()
		if err != nil {
			return nil, fmt.Errorf("windows[%d]: %w", i, err)
		}
		t.wins = append(t.wins, w)
		desc = append(desc, d.describe())
	}
	t.desc = strings.Join(desc, ", ") + " " + t.loc.String()
	return t, nil
}

func (t *timeWindow) Precheck(r *guard.Request) (kind, msg string) {
	now := r.Time
	if now.IsZero() {
		now = time.Now()
	}
	now = now.In(t.loc)
	day, mins := now.Weekday(), now.Hour()*60+now.Minute()
	for _, w := range t.wins {
		if w.from < w.to && w.days[day] && mins >= w.from && mins < w.to ||
			w.from > w.to && (w.days[day] && mins >= w.from || w.days[(day+6)%7] && mins < w.to) {
			return "", ""
		}
	}
	return "outside_time_window", "Request blocked: outside the allowed hours (" + t.desc + ")."
}

func (d windowDef) parse() (window7, error) {
	var w window7
	var err error
	if w.from, err = clock(d.From, "00:00"); err != nil {
		return w, fmt.Errorf("from: %w", err)
	}
	if w.to, err = clock(d.To, "24:00"); err != nil {
		return w, fmt.Errorf("to: %w", err)
	}
	if w.from == w.to || w.from == 24*60 {
		return w, errors.New("from and to must differ, and from can't be 24:00")
	}
	w.days, err = parseDays(d.Days)
	return w, err
}

func (d windowDef) describe() string {
	days := "daily"
	switch v := d.Days.(type) {
	case string:
		days = v
	case []any:
		parts := make([]string, len(v))
		for i, p := range v {
			parts[i] = fmt.Sprint(p)
		}
		days = strings.Join(parts, ",")
	}
	from, to := d.From, d.To
	if from == "" {
		from = "00:00"
	}
	if to == "" {
		to = "24:00"
	}
	return days + " " + from + "–" + to
}

// clock reads "HH:MM" as minutes since midnight; "24:00" is the end of
// the day.
func clock(s, def string) (int, error) {
	if s == "" {
		s = def
	}
	h, m, ok := strings.Cut(s, ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || len(m) != 2 || hh < 0 || mm < 0 || mm > 59 || hh > 24 || hh == 24 && mm != 0 {
		return 0, fmt.Errorf("%q is not a time like 08:30", s)
	}
	return hh*60 + mm, nil
}

var dayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// parseDays reads "mon-fri", "sat", [mon, wed], "weekdays", "weekend"
// or "daily"; nil is every day. Ranges may wrap: "fri-mon".
func parseDays(v any) (days [7]bool, err error) {
	var items []string
	switch v := v.(type) {
	case nil:
		items = []string{"daily"}
	case string:
		items = strings.Split(v, ",")
	case []any:
		for _, it := range v {
			s, ok := it.(string)
			if !ok {
				return days, fmt.Errorf("days: %v is not a day name", it)
			}
			items = append(items, s)
		}
	default:
		return days, errors.New("days must be text like mon-fri or a list of day names")
	}
	for _, it := range items {
		it = strings.ToLower(strings.TrimSpace(it))
		switch it {
		case "daily", "all":
			it = "sun-sat"
		case "weekdays":
			it = "mon-fri"
		case "weekend":
			it = "sat-sun"
		}
		a, b, isRange := strings.Cut(it, "-")
		from, ok1 := dayNames[a]
		to, ok2 := from, true
		if isRange {
			to, ok2 = dayNames[b]
		}
		if !ok1 || !ok2 {
			return days, fmt.Errorf("days: %q is not mon … sun, a range like mon-fri, weekdays, weekend or daily", it)
		}
		for d := from; ; d = (d + 1) % 7 {
			days[d] = true
			if d == to {
				break
			}
		}
	}
	return days, nil
}
