// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"slices"
	"strings"
	"testing"
)

func TestConfigGetSetUnset(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("setup", "--yes", "--no-key"); code != 0 {
		t.Fatal(h.err.String())
	}
	run := func(args ...string) (int, string) {
		code := h.run(append([]string{"config"}, args...)...)
		return code, h.out.String() + h.err.String()
	}

	if code, out := run("set", "limits.providers.openai", "50/s"); code != 0 || !strings.Contains(out, "Set limits.providers.openai") {
		t.Fatalf("set: %d %s", code, out)
	}
	if code, out := run("get", "limits.providers.openai"); code != 0 || out != "50/s\n" {
		t.Errorf("get: %d %q", code, out)
	}
	// A mapping as YAML; comments elsewhere in the file survive.
	if code, out := run("set", "budgets.keys.ci", "{daily_usd: 5}"); code != 0 {
		t.Fatalf("set mapping: %s", out)
	}
	if _, out := run("get", "budgets.keys.ci"); !strings.Contains(out, "daily_usd: 5") {
		t.Errorf("get mapping: %q", out)
	}
	if !strings.Contains(readFile(t, h.configPath()), "# Rate limits (429 + Retry-After)") {
		t.Error("comments lost")
	}

	// An invalid value is refused and the file stays as it was.
	before := readFile(t, h.configPath())
	if code, out := run("set", "limits.providers.openai", "fast please"); code == 0 || !strings.Contains(out, "not changed") {
		t.Errorf("invalid value: %d %s", code, out)
	}
	if readFile(t, h.configPath()) != before {
		t.Error("file changed by a refused value")
	}

	if code, out := run("unset", "limits.providers.openai"); code != 0 || !strings.Contains(out, "Unset") {
		t.Errorf("unset: %d %s", code, out)
	}
	if code, out := run("get", "limits.providers.openai"); code == 0 || !strings.Contains(out, "not set") {
		t.Errorf("get after unset: %d %s", code, out)
	}
	if code, _ := run("unset", "limits.providers.openai"); code == 0 {
		t.Error("unset of a missing key succeeded")
	}
	if code, out := run("path"); code != 0 || strings.TrimSpace(out) != h.configPath() {
		t.Errorf("path: %q", out)
	}

	// The trail names what changed, never the value.
	if _, out := run2(h, "audit", "list"); !strings.Contains(out, "limit.changed") || !strings.Contains(out, "budget.changed") || strings.Contains(out, "50/s") {
		t.Errorf("audit:\n%s", out)
	}
}

func run2(h *harness, args ...string) (int, string) {
	code := h.run(args...)
	return code, h.out.String() + h.err.String()
}

func TestSplitPath(t *testing.T) {
	if got, _ := splitPath(`prices.openai.gpt-4\.1`); !slices.Equal(got, []string{"prices", "openai", "gpt-4.1"}) {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{"", "a..b", ".a", "a."} {
		if _, err := splitPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
