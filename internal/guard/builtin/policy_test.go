// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

func precheck(t *testing.T, rules config.GuardRules, r *guard.Request) guard.Result {
	t.Helper()
	s, err := guard.Build(rules)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Inspect([]byte(`{}`), r)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestIPAllowlist(t *testing.T) {
	rules := config.GuardRules{"ip_allowlist": {"allow": []any{"10.0.0.0/8", "2001:db8::/32", "203.0.113.7"}, "deny": []any{"10.6.6.6"}}}
	for ip, want := range map[string]string{
		"10.1.2.3": "", "2001:db8::42": "", "203.0.113.7": "", "::ffff:10.9.9.9": "",
		"10.6.6.6": "ip_denied", "198.51.100.1": "ip_not_allowed", "": "unknown_ip",
	} {
		r := &guard.Request{}
		if ip != "" {
			r.IP = netip.MustParseAddr(ip)
		}
		res := precheck(t, rules, r)
		switch {
		case want == "" && res.Blocked != nil:
			t.Errorf("%s blocked: %s", ip, res.Message)
		case want != "" && (res.Blocked == nil || res.Blocked.Kind != want || res.Status != http.StatusForbidden):
			t.Errorf("%s: %+v", ip, res)
		}
	}
	res := precheck(t, rules, &guard.Request{IP: netip.MustParseAddr("198.51.100.1")})
	if res.Message != "Request blocked: requests from 198.51.100.1 are not allowed." {
		t.Errorf("message %q", res.Message)
	}
	// Deny only: everyone else passes.
	if res := precheck(t, config.GuardRules{"ip_allowlist": {"deny": []any{"192.0.2.0/24"}}}, &guard.Request{IP: netip.MustParseAddr("8.8.8.8")}); res.Blocked != nil {
		t.Error("deny-only list refused an unlisted address")
	}
	for want, s := range map[string]map[string]any{
		"set allow, deny or both":    {},
		`allow: "office" is not`:     {"allow": []any{"office"}},
		`deny: "10.0.0.0/40" is not`: {"deny": []any{"10.0.0.0/40"}},
	} {
		if _, err := guard.Build(config.GuardRules{"ip_allowlist": s}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestTimeWindow(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	at := func(day int, hm string) time.Time { // 2026-10-19 is a Monday
		h, m, _ := strings.Cut(hm, ":")
		hh, mm := atoi(h), atoi(m)
		return time.Date(2026, 10, 19+day, hh, mm, 0, 0, berlin)
	}
	rules := config.GuardRules{"time_window": {"timezone": "Europe/Berlin", "windows": []any{
		map[string]any{"days": "mon-fri", "from": "08:00", "to": "18:00"},
		map[string]any{"days": []any{"fri"}, "from": "22:00", "to": "02:00"},
		map[string]any{"days": "sun", "from": "10:00"},
	}}}
	for when, open := range map[time.Time]bool{
		at(0, "08:00"): true, at(0, "17:59"): true, at(0, "18:00"): false, at(0, "07:59"): false,
		at(4, "23:30"): true, at(5, "01:59"): true, at(5, "02:00"): false, at(5, "12:00"): false,
		at(6, "10:00"): true, at(6, "23:59"): true, at(0, "01:00"): false, // Sunday's window ends at midnight
		at(0, "09:00").UTC(): true, // the zone of the time doesn't matter
	} {
		res := precheck(t, rules, &guard.Request{Time: when})
		if open != (res.Blocked == nil) {
			t.Errorf("%s: open=%v, got %+v", when.In(berlin).Format("Mon 15:04"), open, res.Blocked)
		}
	}
	res := precheck(t, rules, &guard.Request{Time: at(5, "12:00")})
	if res.Status != http.StatusForbidden || res.Message !=
		"Request blocked: outside the allowed hours (mon-fri 08:00–18:00, fri 22:00–02:00, sun 10:00–24:00 Europe/Berlin)." {
		t.Errorf("%d %q", res.Status, res.Message)
	}
	// Day names, ranges, wrapping and shorthands.
	for _, c := range []struct {
		spec any
		want string
	}{
		{nil, "1111111"}, {"weekdays", "0111110"}, {"weekend", "1000001"}, {"fri-mon", "1100011"},
		{"mon, wed", "0101000"}, {[]any{"sat", "Sun"}, "1000001"}, {"daily", "1111111"},
	} {
		days, err := parseDays(c.spec)
		var got strings.Builder
		for _, d := range days {
			got.WriteString(map[bool]string{true: "1", false: "0"}[d])
		}
		if err != nil || got.String() != c.want {
			t.Errorf("%v: %s %v", c.spec, got.String(), err)
		}
	}
	for want, s := range map[string]map[string]any{
		"set at least one window":          {"timezone": "UTC"},
		`unknown time zone "Mars/Olympus"`: {"timezone": "Mars/Olympus", "windows": []any{map[string]any{}}},
		`windows[0]: from: "8" is not`:     {"windows": []any{map[string]any{"from": "8"}}},
		`windows[0]: to: "24:30" is not`:   {"windows": []any{map[string]any{"to": "24:30"}}},
		"from and to must differ":          {"windows": []any{map[string]any{"from": "09:00", "to": "09:00"}}},
		`"someday" is not mon`:             {"windows": []any{map[string]any{"days": "someday"}}},
		"days: 3 is not a day name":        {"windows": []any{map[string]any{"days": []any{3}}}},
		"days must be text like mon-fri":   {"windows": []any{map[string]any{"days": 5}}},
	} {
		if _, err := guard.Build(config.GuardRules{"time_window": s}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// Without a request time the clock is read; with log nothing blocks.
	if res := precheck(t, config.GuardRules{"time_window": {"action": "log", "windows": []any{map[string]any{"from": "00:00", "to": "00:01"}}}}, &guard.Request{}); res.Blocked != nil {
		t.Error("log must not block")
	}
}
