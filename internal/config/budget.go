// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"fmt"
	"time"
)

// Budget caps spend per calendar day and month. Zero fields are unlimited.
type Budget struct {
	DailyUSD      float64 `yaml:"daily_usd"`
	MonthlyUSD    float64 `yaml:"monthly_usd"`
	DailyTokens   int64   `yaml:"daily_tokens"`
	MonthlyTokens int64   `yaml:"monthly_tokens"`
}

// IsZero reports whether the budget limits nothing.
func (b Budget) IsZero() bool { return b == Budget{} }

// Monthly reports whether the budget has a monthly cap.
func (b Budget) Monthly() bool { return b.MonthlyUSD > 0 || b.MonthlyTokens > 0 }

// Budgets caps what PromptGate lets through. Keys and Providers are keyed
// by name, "*" applying to every name without its own entry; Total covers
// all traffic.
type Budgets struct {
	// Timezone sets where days and months start: an IANA name such as
	// "Europe/Berlin", "Local" or "UTC" (default).
	Timezone  string            `yaml:"timezone"`
	Total     Budget            `yaml:"total"`
	Keys      map[string]Budget `yaml:"keys"`
	Providers map[string]Budget `yaml:"providers"`
	// Users caps each end user, counted per key and user.
	Users map[string]Budget `yaml:"users"`
	// Endpoints caps each AI Gateway endpoint.
	Endpoints map[string]Budget `yaml:"endpoints"`
}

// Location resolves Timezone.
func (b Budgets) Location() (*time.Location, error) {
	if b.Timezone == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(b.Timezone)
}

// IsZero reports whether no budget is configured.
func (b Budgets) IsZero() bool {
	return b.Total.IsZero() && len(b.Keys) == 0 && len(b.Providers) == 0 && len(b.Users) == 0 && len(b.Endpoints) == 0
}

// all calls fn for every configured budget, in a stable order.
func (b Budgets) all(fn func(path string, v Budget)) {
	if !b.Total.IsZero() {
		fn("budgets.total", b.Total)
	}
	for _, n := range sortedKeys(b.Keys) {
		fn("budgets.keys."+n, b.Keys[n])
	}
	for _, n := range sortedKeys(b.Providers) {
		fn("budgets.providers."+n, b.Providers[n])
	}
	for _, n := range sortedKeys(b.Users) {
		fn("budgets.users."+n, b.Users[n])
	}
	for _, n := range sortedKeys(b.Endpoints) {
		fn("budgets.endpoints."+n, b.Endpoints[n])
	}
}

// minStatsForMonthly is the stats history a monthly budget needs to be
// restored correctly after a restart.
const minStatsForMonthly = Duration(31 * 24 * time.Hour)

func (c *Config) validateBudgets() []error {
	var errs []error
	b := c.Budgets
	if _, err := b.Location(); err != nil {
		errs = append(errs, fmt.Errorf("budgets.timezone: unknown time zone %q", b.Timezone))
	}
	monthly := false
	b.all(func(path string, v Budget) {
		if v.DailyUSD < 0 || v.MonthlyUSD < 0 || v.DailyTokens < 0 || v.MonthlyTokens < 0 {
			errs = append(errs, fmt.Errorf("%s: limits must not be negative", path))
		}
		if v.IsZero() {
			errs = append(errs, fmt.Errorf("%s: set at least one of daily_usd, monthly_usd, daily_tokens, monthly_tokens", path))
		}
		monthly = monthly || v.Monthly()
	})
	for _, n := range sortedKeys(b.Users) {
		if n != AnyLimit && !ValidUserID(n, maxUserMaxLength) {
			errs = append(errs, fmt.Errorf("budgets.users.%s: not a valid user id", n))
		}
	}
	if monthly && c.Logging.StatsRetention < minStatsForMonthly {
		errs = append(errs, errors.New("logging.stats_retention: monthly budgets need at least 31d of stats to survive restarts"))
	}
	return errs
}
