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
			(k.Group != GroupRuntime && k.Group != GroupHealth && k.Group != GroupChange) {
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

func TestAction(t *testing.T) {
	for in, want := range map[string]string{
		"login": "auth.login", "budgets_save": "budget.changed", "key_rotate": "key.rotated",
		"mcp_key_create": "key.created", "mcp_restart": "mcp_server.restarted", "mcp_api_set": "api.changed",
		"key.created": "key.created", "webhook_test": "webhook.test", "odd": "other.odd",
	} {
		if got := Action(in); got != want {
			t.Errorf("Action(%q) = %q, want %q", in, got, want)
		}
	}
	for old, c := range legacy {
		if !Known(c) {
			t.Errorf("%s maps to %s, which is not in the catalogue", old, c)
		}
	}
}
