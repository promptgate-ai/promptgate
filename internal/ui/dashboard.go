// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"html/template"
	"net/http"
	"sort"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// dashboard is the home page's data.
type dashboard struct {
	Zone       string // budgets.timezone, where "today" starts
	Empty      bool   // nothing logged yet
	GatewayURL string
	KPIs       []kpi
	Hourly     template.HTML
	Daily      template.HTML
	Models     []topRow
	Keys       []topRow
	Budgets    []budgetRow
	Anomalies  []store.Anomaly
	Info       [][2]string
}

type kpi struct {
	Label, Value, Hint, Delta string
	Accent                    bool
}

type topRow struct {
	Name, Requests, Cost string
	Share                float64 // of the largest row, for the bar
}

type budgetRow struct {
	Scope, Name, Field, Used, Limit string
	Share                           float64
	Tone                            string // ok, warn, err
}

func (u *UI) home(w http.ResponseWriter, r *http.Request, s *session) {
	d, err := u.dashboard(r.Context())
	if err != nil {
		u.fail(w, "dashboard", err)
		return
	}
	u.render(w, r, s, http.StatusOK, "home", page{Title: "Dashboard", Active: "dashboard", Data: d})
}

func (u *UI) dashboard(ctx context.Context) (*dashboard, error) {
	snap := u.opts.Snapshot()
	loc, err := snap.Config.Budgets.Location()
	if err != nil {
		return nil, err
	}
	now := u.now().In(loc)
	y, m, dd := now.Date()
	today := time.Date(y, m, dd, 0, 0, 0, 0, loc)
	d := &dashboard{Zone: loc.String(), GatewayURL: u.opts.GatewayURL, Info: u.info(now)}
	r := u.opts.Requests

	hours, err := r.Series(ctx, now.Add(-47*time.Hour), now, time.Hour)
	if err != nil {
		return nil, err
	}
	var todayReq, yesterdayReq, todayCost, yesterdayCost float64
	for _, p := range hours {
		switch {
		case !p.Start.Before(today):
			todayReq, todayCost = todayReq+float64(p.Requests), todayCost+p.CostUSD
		case !p.Start.Before(today.Add(-24*time.Hour)) && p.Start.Before(now.Add(-24*time.Hour)):
			yesterdayReq, yesterdayCost = yesterdayReq+float64(p.Requests), yesterdayCost+p.CostUSD
		}
	}
	d.Hourly = barChart("Requests per hour, last 24 hours", halfChart, hourlyBars(hours[max(0, len(hours)-24):], loc), func(v float64) string { return count(int64(v)) })
	month, err := u.daily(ctx, d, now, loc)
	if err != nil {
		return nil, err
	}

	stats, err := r.Stats(ctx, today, "")
	if err != nil {
		return nil, err
	}
	var all store.Stat
	if len(stats) > 0 {
		all = stats[0]
	}
	errRate := 0.0
	if all.Requests > 0 {
		errRate = float64(all.Errors) / float64(all.Requests)
	}
	d.KPIs = []kpi{
		{Label: "Requests today", Value: count(all.Requests), Delta: delta(todayReq, yesterdayReq), Hint: "vs. yesterday by now", Accent: true},
		{Label: "Errors", Value: percent(errRate), Hint: count(all.Errors) + " failed"},
		{Label: "Latency p95", Value: millis(all.P95), Hint: "p50 " + millis(all.P50)},
		{Label: "Spend today", Value: usd(all.Cost), Delta: delta(todayCost, yesterdayCost), Hint: usd(month) + " this month"},
	}
	if d.Models, err = top(ctx, r, today, "model"); err != nil {
		return nil, err
	}
	if d.Keys, err = top(ctx, r, today, "key"); err != nil {
		return nil, err
	}
	if d.Budgets, err = u.budgets(ctx, now, 6); err != nil {
		return nil, err
	}
	if d.Anomalies, err = r.Anomalies(ctx, now.Add(-time.Hour)); err != nil {
		return nil, err
	}
	d.Empty = month == 0 && all.Requests == 0 && len(d.Models) == 0
	return d, nil
}

func hourlyBars(hours []store.Point, loc *time.Location) []bar {
	bars := make([]bar, len(hours))
	for i, p := range hours {
		t := p.Start.In(loc)
		bars[i] = bar{Value: float64(p.Requests), Alert: float64(p.Errors),
			Title: t.Format("Mon 15:00") + " · " + count(p.Requests) + " requests, " + count(p.Errors) + " failed · " + usd(p.CostUSD)}
		if t.Hour()%6 == 0 {
			bars[i].Tick = t.Format("15:00")
		}
	}
	return bars
}

// daily draws spend per day over the last 30 days and returns this
// month's spend, from the per-day totals (days in budgets.timezone).
func (u *UI) daily(ctx context.Context, d *dashboard, now time.Time, loc *time.Location) (float64, error) {
	first := time.Date(now.Year(), now.Month(), now.Day()-29, 0, 0, 0, 0, loc)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	from := first
	if monthStart.Before(from) {
		from = monthStart
	}
	pts, err := u.opts.Requests.Daily(ctx, from.Format(time.DateOnly), now.Format(time.DateOnly))
	if err != nil {
		return 0, err
	}
	cost := map[string]float64{}
	month := 0.0
	for _, p := range pts {
		cost[p.Day] = p.CostUSD
		if p.Day >= monthStart.Format(time.DateOnly) {
			month += p.CostUSD
		}
	}
	days := make([]bar, 30)
	for i := range days {
		t := first.AddDate(0, 0, i)
		v := cost[t.Format(time.DateOnly)]
		days[i] = bar{Value: v, Title: t.Format("Mon 2 Jan") + " · " + usd(v)}
		if t.Weekday() == time.Monday {
			days[i].Tick = t.Format("2 Jan")
		}
	}
	d.Daily = barChart("Spend per day, last 30 days", halfChart, days, usd)
	return month, nil
}

// top lists the five busiest groups today.
func top(ctx context.Context, r *store.Reader, since time.Time, by string) ([]topRow, error) {
	stats, err := r.Stats(ctx, since, by)
	if err != nil {
		return nil, err
	}
	sort.Slice(stats, func(i, j int) bool { return stats[i].Requests > stats[j].Requests })
	var out []topRow
	for _, s := range stats[:min(5, len(stats))] {
		name := s.Group
		if name == "" {
			name = "(none)"
		}
		out = append(out, topRow{Name: name, Requests: count(s.Requests), Cost: usd(s.Cost),
			Share: float64(s.Requests) / float64(max(1, stats[0].Requests))})
	}
	return out, nil
}

// budgets lists the budgets closest to their limits first; limit > 0
// keeps that many, and as many end users.
func (u *UI) budgets(ctx context.Context, now time.Time, limit int) ([]budgetRow, error) {
	lines, err := budget.Status(ctx, u.opts.Requests, u.opts.Snapshot().Config, now, limit)
	if err != nil || len(lines) == 0 {
		return nil, err
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Share() > lines[j].Share() })
	if limit > 0 {
		lines = lines[:min(limit, len(lines))]
	}
	var out []budgetRow
	for _, l := range lines {
		row := budgetRow{Scope: l.Scope, Name: l.Name, Field: l.Field, Share: min(1, l.Share()), Tone: "ok"}
		if l.Field == "daily_usd" || l.Field == "monthly_usd" {
			row.Used, row.Limit = usd(l.Used), usd(l.Limit)
		} else {
			row.Used, row.Limit = count(int64(l.Used)), count(int64(l.Limit))
		}
		switch s := l.Share(); {
		case s >= 1:
			row.Tone = "err"
		case s >= 0.8:
			row.Tone = "warn"
		}
		out = append(out, row)
	}
	return out, nil
}

// info describes the running gateway.
func (u *UI) info(now time.Time) [][2]string {
	snap := u.opts.Snapshot()
	c := snap.Config
	out := [][2]string{
		{"Gateway", u.opts.GatewayURL},
		{"Default provider", snap.Providers.Default.Name},
		{"Auth mode", string(c.Auth.Mode)},
		{"pg_ keys", count(int64(snap.Keys.Len()))},
		{"Model aliases", count(int64(len(snap.Aliases)))},
		{"AI Gateway endpoints", count(int64(snap.Endpoints.Len()))},
	}
	if !u.opts.Started.IsZero() {
		out = append(out, [2]string{"Up for", uptime(now.Sub(u.opts.Started))})
	}
	return out
}
