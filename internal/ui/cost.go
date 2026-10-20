// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

type choice struct{ Key, Label string }

var (
	costRanges = []choice{{"7d", "Last 7 days"}, {"30d", "Last 30 days"}, {"90d", "Last 90 days"},
		{"month", "This month"}, {"lastmonth", "Last month"}}
	costGroups = []choice{{"model", "Model"}, {"provider", "Provider"}, {"key", "Key"},
		{"endpoint", "Endpoint"}, {"user", "End user"}}
)

// span is a range of whole days in budgets.timezone.
type span struct{ first, last time.Time }

func (s span) days() int { return int(s.last.Sub(s.first).Hours()/24+0.5) + 1 }

// costSpan resolves a range key; prev is the span just before, as long.
func costSpan(key string, now time.Time) (cur, prev span) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch key {
	case "month":
		cur = span{today.AddDate(0, 0, 1-today.Day()), today}
		return cur, span{cur.first.AddDate(0, -1, 0), cur.first.AddDate(0, -1, today.Day()-1)}
	case "lastmonth":
		first := today.AddDate(0, 0, 1-today.Day()).AddDate(0, -1, 0)
		cur = span{first, first.AddDate(0, 1, -1)}
		pf := first.AddDate(0, -1, 0)
		return cur, span{pf, pf.AddDate(0, 1, -1)}
	}
	n := map[string]int{"7d": 7, "30d": 30, "90d": 90}[key]
	cur = span{today.AddDate(0, 0, 1-n), today}
	return cur, span{cur.first.AddDate(0, 0, -n), cur.first.AddDate(0, 0, -1)}
}

// costPage is the cost page's data.
type costPage struct {
	Range, By       string
	Ranges, Groups  []choice
	From, To, Zone  string
	KPIs            []kpi
	Chart           template.HTML
	Rows            []costRow
	Total           costRow
	Unpriced        int64
	Budgets         []budgetRow
	CSV, GroupLabel string
	BeyondRetention bool
	RetentionDays   int
}

type costRow struct {
	Name, Sub                              string
	Requests, Errors, Tokens, Cost, PerReq string
	Share                                  float64
	cost                                   float64
}

func pick(v string, from []choice, def string) string {
	if slices.ContainsFunc(from, func(c choice) bool { return c.Key == v }) {
		return v
	}
	return def
}

func (u *UI) cost(w http.ResponseWriter, r *http.Request, s *session) {
	q := r.URL.Query()
	p, err := u.costData(r, pick(q.Get("range"), costRanges, "30d"), pick(q.Get("by"), costGroups, "model"))
	if err != nil {
		u.fail(w, "cost", err)
		return
	}
	u.render(w, r, s, http.StatusOK, "cost", page{Title: "Cost", Active: "cost", Data: p})
}

func (u *UI) costData(r *http.Request, rng, by string) (*costPage, error) {
	ctx := r.Context()
	snap := u.opts.Snapshot()
	loc, _ := snap.Config.Budgets.Location() // validated on load
	now := u.now().In(loc)
	cur, prev := costSpan(rng, now)
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	rows, err := u.opts.Requests.DailyBy(ctx, day(cur.first), day(cur.last), by)
	if err != nil {
		return nil, err
	}
	before, err := u.opts.Requests.DailyBy(ctx, day(prev.first), day(prev.last), "")
	if err != nil {
		return nil, err
	}
	keep := int(snap.Config.Logging.StatsRetention.Std().Hours() / 24)
	p := &costPage{Range: rng, By: by, Ranges: costRanges, Groups: costGroups, Zone: loc.String(),
		From: cur.first.Format("2 Jan 2006"), To: cur.last.Format("2 Jan 2006"),
		BeyondRetention: keep > 0 && now.Sub(cur.first) > time.Duration(keep)*24*time.Hour, RetentionDays: keep}
	for _, g := range costGroups {
		if g.Key == by {
			p.GroupLabel = g.Label
		}
	}
	v := url.Values{"range": {rng}, "by": {by}}
	p.CSV = u.opts.Mount + "/cost.csv?" + v.Encode()

	perDay := map[string]float64{}
	groups := map[[2]string]*store.DayGroup{}
	var total store.DayGroup
	for _, g := range rows {
		perDay[g.Day] += g.CostUSD
		k := [2]string{g.Group, g.Key}
		a := groups[k]
		if a == nil {
			a = &store.DayGroup{Group: g.Group, Key: g.Key}
			groups[k] = a
		}
		addDay(a, g)
		addDay(&total, g)
	}
	var prevTotal store.DayGroup
	for _, g := range before {
		addDay(&prevTotal, g)
	}
	p.Unpriced = total.Unpriced
	p.Total = viewCost(total, total.CostUSD)
	for _, a := range groups {
		row := viewCost(*a, total.CostUSD)
		row.Name, row.Sub = or(a.Group, "(none)"), a.Key
		p.Rows = append(p.Rows, row)
	}
	slices.SortFunc(p.Rows, func(a, b costRow) int { return cmp.Or(cmp.Compare(b.cost, a.cost), cmp.Compare(a.Name, b.Name)) })

	perReq := func(g store.DayGroup) float64 { return g.CostUSD / float64(max(1, g.Requests)) }
	p.KPIs = []kpi{
		{Label: "Spend", Value: usd(total.CostUSD), Delta: delta(total.CostUSD, prevTotal.CostUSD), Hint: "vs. the period before", Accent: true},
		{Label: "Requests", Value: count(total.Requests), Delta: delta(float64(total.Requests), float64(prevTotal.Requests)), Hint: percent(float64(total.Errors)/float64(max(1, total.Requests))) + " failed"},
		{Label: "Per request", Value: usd(perReq(total)), Hint: "on average"},
		{Label: "Tokens", Value: count(total.Input + total.Output), Hint: count(total.Input) + " in · " + count(total.Output) + " out"},
	}
	bars := make([]bar, cur.days())
	for i := range bars {
		t := cur.first.AddDate(0, 0, i)
		c := perDay[day(t)]
		bars[i] = bar{Value: c, Title: t.Format("Mon 2 Jan") + " · " + usd(c)}
		if (len(bars) <= 31 && t.Weekday() == time.Monday) || (len(bars) > 31 && t.Day() == 1) || len(bars) <= 7 {
			bars[i].Tick = t.Format("2 Jan")
		}
	}
	p.Chart = barChart("Spend per day", wideChart, bars, usd)
	if p.Budgets, err = u.budgets(ctx, now, 50); err != nil {
		return nil, err
	}
	return p, nil
}

func addDay(a *store.DayGroup, g store.DayGroup) {
	a.Requests += g.Requests
	a.Errors += g.Errors
	a.Input += g.Input
	a.Output += g.Output
	a.Cache += g.Cache
	a.Unpriced += g.Unpriced
	a.CostUSD += g.CostUSD
}

func viewCost(g store.DayGroup, total float64) costRow {
	row := costRow{Requests: count(g.Requests), Errors: count(g.Errors), Tokens: count(g.Input) + " → " + count(g.Output),
		Cost: usd(g.CostUSD), PerReq: usd(g.CostUSD / float64(max(1, g.Requests))), cost: g.CostUSD}
	if total > 0 {
		row.Share = g.CostUSD / total
	}
	return row
}
