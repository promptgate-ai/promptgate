// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseRate(t *testing.T) {
	good := map[string]Rate{
		"60/m":    {60, time.Minute},
		" 10 / s": {10, time.Second},
		"1000/h":  {1000, time.Hour},
		"5000/d":  {5000, 24 * time.Hour},
		"100/10s": {100, 10 * time.Second},
		"7/2d":    {7, 48 * time.Hour},
	}
	for in, want := range good {
		got, err := ParseRate(in)
		if err != nil || got != want {
			t.Errorf("ParseRate(%q) = %v %v", in, got, err)
		}
		if back, _ := ParseRate(got.String()); back != got {
			t.Errorf("round trip %q → %q", in, got.String())
		}
	}
	for _, in := range []string{"", "60", "0/m", "-1/s", "x/m", "10/", "10/fortnight", "10/0s", "10/-1s"} {
		if _, err := ParseRate(in); err == nil {
			t.Errorf("ParseRate(%q): expected error", in)
		}
	}
	if r := (Rate{N: 90, Per: time.Minute}); r.PerSecond() != 1.5 || r.String() != "90/m" {
		t.Errorf("%v %v", r.PerSecond(), r)
	}
}

func TestLimitsYAML(t *testing.T) {
	path := write(t, `limits:
  keys:
    "*": 60/m
    ci: {requests: 600/m, burst: 50}
  providers:
    openai: {requests: 50/s}
  users:
    "*": 30/m
    "auth0|vip": {requests: 300/m, burst: 50}
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	l := cfg.Limits
	if l.Keys["*"].Requests.N != 60 || l.Keys["*"].Capacity() != 60 {
		t.Errorf("short form: %+v", l.Keys["*"])
	}
	if ci := l.Keys["ci"]; ci.Requests.N != 600 || ci.Capacity() != 50 {
		t.Errorf("long form: %+v", ci)
	}
	if l.Users["*"].Requests.N != 30 || l.Users["auth0|vip"].Capacity() != 50 {
		t.Errorf("users: %+v", l.Users)
	}
	if l.Providers["openai"].Requests.Per != time.Second {
		t.Errorf("providers: %+v", l.Providers)
	}
	bad := map[string]string{
		"invalid rate":         "limits:\n  keys:\n    a: lots\n",
		"not found in limit":   "limits:\n  keys:\n    a: {requets: 1/s}\n",
		"requests is required": "limits:\n  keys:\n    a: {burst: 5}\n",
		"burst must not":       "limits:\n  keys:\n    a: {requests: 1/s, burst: -1}\n",
		"whole number":         "limits:\n  keys:\n    a: {requests: 1/s, burst: x}\n",
		"must be":              "limits:\n  keys:\n    a: [1/s]\n",
		"limits.users.has space: not a valid user id": "limits:\n  users:\n    has space: 1/s\n",
		"limits.users.u: requests is required":        "limits:\n  users:\n    u: {burst: 1}\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}
