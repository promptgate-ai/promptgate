// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLogsAndStatsByUser(t *testing.T) {
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "pricing:\n  openai/mock-1: {input: 1, output: 2}\n")
	post(t, addr, `{"model":"mock-1","user":"alice"}`)
	post(t, addr, `{"model":"mock-1","user":"alice"}`)
	post(t, addr, `{"model":"mock-1","user":"bob"}`)
	post(t, addr, `{"model":"mock-1"}`)
	stop()

	if code := h.run("logs", "--user", "alice"); code != 0 {
		t.Fatalf("logs: %s", h.err)
	}
	if lines := strings.Split(strings.TrimSpace(h.out.String()), "\n"); len(lines) != 2 || !strings.Contains(lines[0], "user=alice") {
		t.Errorf("logs --user:\n%s", h.out)
	}
	h.run("logs", "--json", "-n", "1")
	var row jsonRow
	if err := json.Unmarshal(h.out.Bytes(), &row); err != nil || row.User != "" {
		t.Errorf("request without user: %s", h.out)
	}
	if code := h.run("stats", "--by", "user"); code != 0 {
		t.Fatalf("stats: %s", h.err)
	}
	out := h.out.String()
	if !strings.Contains(out, "USER") || strings.Index(out, "alice") > strings.Index(out, "bob") ||
		!strings.Contains(out, "(passthrough)") || strings.Contains(out, "P50") {
		t.Errorf("stats --by user:\n%s", out)
	}
	h.run("stats", "--by", "user", "--top", "1", "--json")
	var stats []statJSON
	if err := json.Unmarshal(h.out.Bytes(), &stats); err != nil || len(stats) != 1 || stats[0].Group != "alice" || stats[0].Requests != 2 {
		t.Errorf("json: %s", h.out)
	}
	if code := h.run("stats", "--key", "shop"); code != 1 || !strings.Contains(h.err.String(), "--key works with --by user") {
		t.Errorf("--key without --by user: %s", h.err)
	}
}

func TestLogsUserHashed(t *testing.T) {
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "users:\n  log: hashed\n  hash_key: 0123456789abcdef\n")
	post(t, addr, `{"model":"mock-1","user":"alice"}`)
	stop()
	h.run("logs", "--json")
	var row jsonRow
	if err := json.Unmarshal(h.out.Bytes(), &row); err != nil || !strings.HasPrefix(row.User, "u_") || len(row.User) != 18 {
		t.Fatalf("hashed user: %s", h.out)
	}
	// --user takes the id clients send; it is hashed like the log.
	h.run("logs", "--user", "alice")
	if !strings.Contains(h.out.String(), "user="+row.User) {
		t.Errorf("logs --user alice:\n%s", h.out)
	}
}
