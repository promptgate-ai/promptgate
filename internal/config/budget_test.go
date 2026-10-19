// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
	"time"
)

func TestBudgetsYAML(t *testing.T) {
	path := write(t, `budgets:
  timezone: Europe/Berlin
  total: {monthly_usd: 1000}
  keys:
    "*": {daily_usd: 5}
    ci: {daily_tokens: 1000000, monthly_usd: 100}
  providers:
    openai: {monthly_usd: 500}
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.Budgets
	if b.Total.MonthlyUSD != 1000 || b.Keys["*"].DailyUSD != 5 || b.Keys["ci"].DailyTokens != 1_000_000 || b.Providers["openai"].MonthlyUSD != 500 {
		t.Errorf("budgets = %+v", b)
	}
	if loc, _ := b.Location(); loc.String() != "Europe/Berlin" || b.IsZero() || !b.Total.Monthly() {
		t.Errorf("location %v", loc)
	}
	if cfg.Logging.StatsRetention.Std() != 90*24*time.Hour {
		t.Errorf("stats retention default = %v", cfg.Logging.StatsRetention)
	}
	if loc, _ := (Budgets{}).Location(); loc != time.UTC || !(Budgets{}).IsZero() {
		t.Error("default time zone must be UTC")
	}
}

func TestBudgetsInvalid(t *testing.T) {
	bad := map[string]string{
		"unknown time zone":                      "budgets:\n  timezone: Mars/Olympus\n",
		"must not be negative":                   "budgets:\n  keys:\n    a: {daily_usd: -1}\n",
		"set at least one":                       "budgets:\n  providers:\n    openai: {}\n",
		"need at least 31d":                      "logging: {stats_retention: 7d}\nbudgets:\n  total: {monthly_tokens: 5}\n",
		"field daily_dollars not":                "budgets:\n  total: {daily_dollars: 5}\n",
		"budgets.users.a b: not a valid user id": "budgets:\n  users:\n    a b: {daily_usd: 1}\n",
		"budgets.users.u: set at least one":      "budgets:\n  users:\n    u: {}\n",
		"monthly budgets need at least 31d":      "logging: {stats_retention: 7d}\nbudgets:\n  users:\n    \"*\": {monthly_usd: 5}\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	cfg, _, err := Load(Options{Path: write(t, "budgets:\n  users:\n    \"*\": {daily_usd: 2}\n"), Getenv: env(nil)})
	if err != nil || cfg.Budgets.IsZero() || cfg.Budgets.Users["*"].DailyUSD != 2 {
		t.Errorf("users budget: %v %+v", err, cfg.Budgets)
	}
	// Daily budgets don't need long stats history.
	ok := "logging: {stats_retention: 2d}\nbudgets:\n  total: {daily_usd: 5}\n"
	if _, _, err := Load(Options{Path: write(t, ok), Getenv: env(nil)}); err != nil {
		t.Errorf("daily budget with short stats: %v", err)
	}
}
