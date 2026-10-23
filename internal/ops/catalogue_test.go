// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"strings"
	"testing"
)

func TestCatalogue(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range Catalogue() {
		if seen[k.Type] || !strings.Contains(k.Type, ".") || k.Doc == "" ||
			(k.Group != GroupRuntime && k.Group != GroupHealth) {
			t.Errorf("bad entry %+v", k)
		}
		seen[k.Type] = true
		if !Known(k.Type) {
			t.Errorf("%s not known", k.Type)
		}
	}
	if Known("budget") || Known("nope.nope") {
		t.Error("unknown type reported known")
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, typ string
		want         bool
	}{
		{"*", BudgetExceeded, true},
		{"budget.*", BudgetExceeded, true},
		{"budget.*", BudgetWarning, true},
		{"budget.*", "budgets.x", false},
		{"mcp.*", MCPServerDown, true},
		{BudgetExceeded, BudgetExceeded, true},
		{BudgetExceeded, BudgetWarning, false},
		{"budget", BudgetExceeded, false},
	} {
		if got := Match(c.pattern, c.typ); got != c.want {
			t.Errorf("Match(%q, %q) = %v", c.pattern, c.typ, got)
		}
	}
	if !MatchAny([]string{"x.y", "oauth.*"}, OAuthReconnect) || MatchAny(nil, OAuthReconnect) {
		t.Error("MatchAny")
	}
}

func TestCheckPattern(t *testing.T) {
	for _, ok := range []string{"*", "budget.*", "mcp.server_down", "anomaly.*"} {
		if err := CheckPattern(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"budget", "budgets.*", "mcp.server.down", ""} {
		if CheckPattern(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
