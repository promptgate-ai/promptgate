// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func usedTokens(at time.Time, key, provider string, n string) event.Event {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":` + n + `}}`))
	return event.Event{Time: at, Key: key, Provider: provider, Preset: provider, Model: "m", Status: 200, Tap: tap}
}

func TestBudgetsSurviveRestart(t *testing.T) {
	cost := func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 100, true }
	path := filepath.Join(t.TempDir(), "promptgate.db")
	w, err := store.Open(path, store.Options{Cost: cost})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	w.Observe(usedTokens(now, "ci", "openai", "100"))
	w.Observe(usedTokens(now, "", "groq", "7"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Budgets.Total = config.Budget{DailyUSD: 1}
	tr, err := openBudgets(cfg, path, cost, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if s := tr.Spent(budget.ScopeKey, "ci", now); s.DayTokens != 100 || s.MonthUSD != 1 {
		t.Errorf("ci after restart = %+v", s)
	}
	if s := tr.Spent(budget.ScopeProvider, "groq", now); s.DayTokens != 7 {
		t.Errorf("groq = %+v", s)
	}
	if s := tr.Spent(budget.ScopeTotal, "", now); s.DayTokens != 107 {
		t.Errorf("total = %+v", s)
	}
	if s := tr.Spent(budget.ScopeKey, "", now); s != (budget.Spend{}) {
		t.Errorf("passthrough must not become a key: %+v", s)
	}
}

func TestBudgetsWithoutLog(t *testing.T) {
	cfg := config.Default()
	cfg.Budgets.Timezone = "Mars/Olympus"
	if _, err := openBudgets(cfg, "", nil, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("bad time zone must fail")
	}
	cfg.Budgets = config.Budgets{Total: config.Budget{DailyUSD: 1}}
	tr, err := openBudgets(cfg, "", nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	tr.Close()
	if _, err := openBudgets(cfg, filepath.Join(t.TempDir(), "missing.db"), nil, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("unreadable log must fail")
	}
}

func TestBudgetsEndToEnd(t *testing.T) {
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "pricing:\n  openai/mock-1: {input: 1, output: 2}\n"+
		"budgets:\n  total: {monthly_usd: 100}\n  providers:\n    groq: {daily_tokens: 1}\n")
	status := func(model string) int {
		req, _ := http.NewRequest("POST", "http://"+addr+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`"}`))
		req.Header.Set("Authorization", "Bearer sk-client")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	// Served traffic is charged: groq's single-token budget is gone after
	// one request (charging is asynchronous, so allow it a moment).
	post(t, addr, `{"model":"groq:m"}`)
	waitFor(t, func() bool { return status("groq:m") == 402 })
	post(t, addr, `{"model":"mock-1"}`)
	stop()

	if code := h.run("budgets"); code != 0 {
		t.Fatalf("budgets: %d %s", code, h.err)
	}
	out := h.out.String()
	for _, want := range []string{"total", "monthly_usd", "$100.00", "provider groq daily_tokens"} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), strings.Join(strings.Fields(want), " ")) {
			t.Errorf("budgets output lacks %q:\n%s", want, out)
		}
	}
	h.run("budgets", "--json")
	var lines []budgetLine
	if err := json.Unmarshal(h.out.Bytes(), &lines); err != nil || len(lines) != 2 || lines[1].Name != "groq" || lines[1].Used < 1 {
		t.Errorf("budgets json = %s (%v)", h.out, err)
	}
}

func TestBudgetLinesExpandWildcards(t *testing.T) {
	cfg := config.Default()
	cfg.Keys = []config.Key{{Name: "a"}, {Name: "b"}}
	cfg.Endpoints = map[string]config.Endpoint{"chat": {Model: "m"}}
	cfg.Budgets = config.Budgets{
		Keys:      map[string]config.Budget{"*": {DailyUSD: 1}, "b": {MonthlyTokens: 10}},
		Providers: map[string]config.Budget{"*": {DailyTokens: 5}},
		Endpoints: map[string]config.Budget{"*": {MonthlyUSD: 3}},
	}
	lines := budgetLines(cfg, store.Spending{Keys: map[string]store.Spend{"a": {DayUSD: 0.5}},
		Providers: map[string]store.Spend{"openai": {DayTokens: 3}, "groq": {DayTokens: 1}},
		Endpoints: map[string]store.Spend{"chat": {MonthUSD: 1}}})
	got := []string{}
	for _, l := range lines {
		got = append(got, l.Scope+":"+l.Name+":"+l.Field)
	}
	want := "key:a:daily_usd key:b:monthly_tokens provider:groq:daily_tokens provider:openai:daily_tokens endpoint:chat:monthly_usd"
	if strings.Join(got, " ") != want {
		t.Errorf("lines = %v", got)
	}
}

func TestUserBudgetsRestoreAndList(t *testing.T) {
	cost := func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 100, true }
	path := filepath.Join(t.TempDir(), "promptgate.db")
	w, err := store.Open(path, store.Options{Cost: cost})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, u := range []struct{ key, user, n string }{{"shop", "alice", "90"}, {"shop", "bob", "10"}, {"", "carl", "50"}} {
		e := usedTokens(now, u.key, "openai", u.n)
		e.User = u.user
		w.Observe(e)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	tr, err := openBudgets(cfg, path, cost, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if s := tr.Spent(budget.ScopeUser, budget.UserName("shop", "alice"), now); s.DayTokens != 90 || s.MonthUSD != 0.9 {
		t.Errorf("alice after restart = %+v", s)
	}
	if s := tr.Spent(budget.ScopeUser, budget.UserName("", "carl"), now); s.DayTokens != 50 {
		t.Errorf("passthrough user after restart = %+v", s)
	}

	cfg.Budgets.Users = map[string]config.Budget{"*": {DailyUSD: 1}, "bob": {DailyTokens: 20}, "dora": {DailyUSD: 3}}
	spend, err := func() (map[[2]string]store.Spend, error) {
		r, err := store.OpenReader(path)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return r.UserSpending(t.Context(), day, day.AddDate(0, 0, 1-day.Day()), time.UTC)
	}()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range userBudgetLines(cfg, spend, 0) {
		got = append(got, l.Name+" "+l.Field)
	}
	// Most used first: alice 90 % (of "*"), carl 50 %, bob 50 % (own entry), dora unused.
	if strings.Join(got, ", ") != "shop/alice daily_usd, /carl daily_usd, shop/bob daily_tokens, dora daily_usd" {
		t.Errorf("lines: %v", got)
	}
	if n := len(userBudgetLines(cfg, spend, 2)); n != 2 {
		t.Errorf("top 2: %d lines", n)
	}
}
