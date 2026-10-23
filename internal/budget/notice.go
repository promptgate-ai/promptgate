// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"strconv"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
)

// WarnAt is the share of a budget from which budget.warning fires.
const WarnAt = 0.8

// SetEvents reports budgets that reach WarnAt or run out on b, once per
// scope, limit and period. Call it before the tracker is used.
func (t *Tracker) SetEvents(b *ops.Bus) { t.events = b }

// notice publishes what the spend s of name means for each limit of b.
// It runs on the request path: below WarnAt it is four comparisons.
func (t *Tracker) notice(scope Scope, name string, b config.Budget, s Spend, now time.Time) {
	limits := [4]struct {
		field        string
		limit, spent float64
		daily        bool
	}{
		{"daily_usd", b.DailyUSD, s.DayUSD, true},
		{"daily_tokens", float64(b.DailyTokens), float64(s.DayTokens), true},
		{"monthly_usd", b.MonthlyUSD, s.MonthUSD, false},
		{"monthly_tokens", float64(b.MonthlyTokens), float64(s.MonthTokens), false},
	}
	for _, l := range limits {
		if l.limit <= 0 || l.spent < l.limit*WarnAt {
			continue
		}
		typ := ops.BudgetWarning
		if l.spent >= l.limit {
			typ = ops.BudgetExceeded
		}
		w := t.window(now)
		end := w.monthEnd
		if l.daily {
			end = w.dayEnd
		}
		reset := time.Unix(end, 0).In(t.loc)
		key := typ + "\x00" + scope.String() + "\x00" + name + "\x00" + l.field + "\x00" + strconv.FormatInt(end, 10)
		data := map[string]any{"scope": scope.String(), "field": l.field, "limit": l.limit, "spent": l.spent,
			"reset": reset.Format(time.RFC3339)}
		switch scope {
		case ScopeTotal:
		case ScopeUser: // named key\x00user, the user as logged
			data["key"], data["user"], _ = strings.Cut(name, "\x00")
		default:
			data["name"] = name
		}
		t.events.Once(key, reset, typ, data)
	}
}
