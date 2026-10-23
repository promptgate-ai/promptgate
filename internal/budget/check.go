// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"strconv"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// Exceeded describes a used-up budget.
type Exceeded struct {
	Field        string // "daily_usd", "monthly_tokens", …
	Limit, Spent float64
	Reset        time.Time // when the period starts over
}

// String renders the limit for an error message.
func (x *Exceeded) String() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 0, 64) }
	unit := " tokens"
	if x.Field == "daily_usd" || x.Field == "monthly_usd" {
		f = func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
		unit = " USD"
	}
	return x.Field + " " + f(x.Limit) + unit + " reached (spent " + f(x.Spent) + "); resets " +
		x.Reset.Format("2006-01-02 15:04 MST")
}

// Check reports the first limit of b that name's spend has reached.
func (t *Tracker) Check(scope Scope, name string, b config.Budget, now time.Time) *Exceeded {
	s := t.Spent(scope, name, now)
	if t.events != nil {
		t.notice(scope, name, b, s, now)
	}
	var x *Exceeded
	daily := true
	switch {
	case b.DailyUSD > 0 && s.DayUSD >= b.DailyUSD:
		x = &Exceeded{Field: "daily_usd", Limit: b.DailyUSD, Spent: s.DayUSD}
	case b.DailyTokens > 0 && s.DayTokens >= b.DailyTokens:
		x = &Exceeded{Field: "daily_tokens", Limit: float64(b.DailyTokens), Spent: float64(s.DayTokens)}
	case b.MonthlyUSD > 0 && s.MonthUSD >= b.MonthlyUSD:
		x, daily = &Exceeded{Field: "monthly_usd", Limit: b.MonthlyUSD, Spent: s.MonthUSD}, false
	case b.MonthlyTokens > 0 && s.MonthTokens >= b.MonthlyTokens:
		x, daily = &Exceeded{Field: "monthly_tokens", Limit: float64(b.MonthlyTokens), Spent: float64(s.MonthTokens)}, false
	default:
		return nil
	}
	w := t.window(now)
	end := w.monthEnd
	if daily {
		end = w.dayEnd
	}
	x.Reset = time.Unix(end, 0).In(t.loc)
	return x
}
