// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"log/slog"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// openBudgets starts the spend tracker and restores this day's and
// month's spend from the request log, so a restart doesn't reset budgets.
// It always runs, even without budgets configured, so budgets added by a
// reload start from the true spend.
func openBudgets(cfg *config.Config, logPath string, cost func(event.Event) (float64, bool), log *slog.Logger) (*budget.Tracker, error) {
	loc, err := cfg.Budgets.Location()
	if err != nil {
		return nil, err
	}
	t := budget.New(loc, cost)
	if logPath == "" {
		if !cfg.Budgets.IsZero() {
			log.Warn("request log is off — budgets count from zero after every restart")
		}
		return t, nil
	}
	if err := seedBudgets(t, logPath, loc, time.Now()); err != nil {
		t.Close()
		return nil, err
	}
	return t, nil
}

func seedBudgets(t *budget.Tracker, logPath string, loc *time.Location, now time.Time) error {
	r, err := store.OpenReader(logPath)
	if err != nil {
		return err
	}
	defer r.Close()
	y, m, d := now.In(loc).Date()
	sp, err := r.Spending(context.Background(),
		time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, 1, 0, 0, 0, 0, loc))
	if err != nil {
		return err
	}
	var total budget.Spend
	for name, s := range sp.Keys {
		sp := budget.Spend(s)
		total.DayUSD, total.MonthUSD = total.DayUSD+sp.DayUSD, total.MonthUSD+sp.MonthUSD
		total.DayTokens, total.MonthTokens = total.DayTokens+sp.DayTokens, total.MonthTokens+sp.MonthTokens
		if name != "" { // passthrough traffic has no key
			t.Seed(budget.ScopeKey, name, sp, now)
		}
	}
	for name, s := range sp.Providers {
		t.Seed(budget.ScopeProvider, name, budget.Spend(s), now)
	}
	for name, s := range sp.Endpoints {
		t.Seed(budget.ScopeEndpoint, name, budget.Spend(s), now)
	}
	t.Seed(budget.ScopeTotal, "", total, now)
	users, err := r.UserSpending(context.Background(), time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, 1, 0, 0, 0, 0, loc), loc)
	if err != nil {
		return err
	}
	for ku, s := range users {
		t.Seed(budget.ScopeUser, budget.UserName(ku[0], ku[1]), budget.Spend(s), now)
	}
	return nil
}
