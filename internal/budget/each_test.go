// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"testing"
	"time"
)

func TestEach(t *testing.T) {
	tr := newTracker(t)
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, berlin)
	tr.Observe(req(now, "ci", "openai", 100))
	tr.Seed(ScopeKey, "old", Spend{DayUSD: 1, MonthUSD: 1}, now.AddDate(0, -1, 0)) // last month: skipped
	tr.Flush()
	got := map[string]Spend{}
	tr.Each(now, func(scope Scope, name string, s Spend) { got[scope.String()+"/"+name] = s })
	want := Spend{DayUSD: 1, MonthUSD: 1, DayTokens: 100, MonthTokens: 100}
	if len(got) != 3 || got["key/ci"] != want || got["provider/openai"] != want || got["total/"] != want {
		t.Errorf("Each = %+v", got)
	}
}
