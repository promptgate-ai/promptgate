// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

func TestSpending(t *testing.T) {
	now := time.Now()
	day := now.Truncate(time.Hour).Add(-time.Hour) // "today" began an hour ago
	month := day.Add(-48 * time.Hour)
	at := func(e event.Event, ts time.Time, key string) event.Event { e.Time, e.Key = ts, key; return e }
	viaEndpoint := at(ev("openai", "gpt", 200, time.Millisecond, 1, 1), now, "ci")
	viaEndpoint.Ext().Endpoint = "summarize"
	cost := func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 100, true }
	path := fill(t, Options{Cost: cost},
		at(ev("openai", "gpt", 200, time.Millisecond, 10, 10), now, "ci"),                   // today
		at(ev("openai", "gpt", 200, time.Millisecond, 50, 50), day.Add(-time.Hour), "ci"),   // this month
		at(ev("groq", "llama", 200, time.Millisecond, 5, 5), now, ""),                       // passthrough
		at(ev("openai", "gpt", 200, time.Millisecond, 999, 0), month.Add(-time.Hour), "ci"), // last month
		viaEndpoint,
	)
	sp, err := reader(t, path).Spending(context.Background(), day, month)
	if err != nil {
		t.Fatal(err)
	}
	keys, providers := sp.Keys, sp.Providers
	if e := sp.Endpoints["summarize"]; len(sp.Endpoints) != 1 || e.DayTokens != 2 {
		t.Errorf("endpoints = %+v", sp.Endpoints)
	}
	if ci := keys["ci"]; ci.DayTokens != 22 || ci.MonthTokens != 122 || ci.DayUSD != 0.22 || ci.MonthUSD != 1.22 {
		t.Errorf("ci = %+v", ci)
	}
	if openai := providers["openai"]; openai.MonthTokens != 122 {
		t.Errorf("openai = %+v", openai)
	}
	if g := providers["groq"]; g.DayTokens != 10 || keys[""].DayTokens != 10 {
		t.Errorf("groq = %+v, passthrough = %+v", g, keys[""])
	}
}
