// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestKeyTools(t *testing.T) {
	e := newEnv(t, baseConfig)
	out, isErr := e.call("key_create", `{"name":"agent","mcp":["docs"],"control":"read","access":{"*":"read","mcp:docs":"write"},"approve":"delete"}`)
	var plain string
	if i := strings.Index(out, `"key":"pg_`); i >= 0 {
		plain = out[i+7 : i+7+strings.Index(out[i+7:], `"`)]
	}
	if isErr || plain == "" || !strings.Contains(out, "Shown once") {
		t.Fatalf("key_create: %s", out)
	}
	k, ok := e.snap.Load().Keys.Lookup(plain)
	if !ok || k.Name != "agent" || len(k.MCP) != 1 || !k.Control.Reads() || k.Control.Writes() || k.ToolLevel("docs", "x") != config.AccessWrite || k.Approve != config.ClassDelete {
		t.Errorf("the gateway knows the new key: %+v %v", k, ok)
	}
	if f := e.file("keys.yaml"); strings.Contains(f, plain) || !strings.Contains(f, "control: read") {
		t.Errorf("keys file:\n%s", f)
	}
	if a := e.audits[0]; a.Actor != "mcp:admin" || a.Action != "key_create" || a.IP != "127.0.0.1" || !strings.Contains(a.Detail, "agent in keys.yaml") {
		t.Errorf("audit = %+v", a)
	}
	for args, want := range map[string]string{
		`{"name":"agent"}`:                          "already exists",
		`{"name":"inline"}`:                         "already exists",
		`{"name":"x","mcp":["ghost"]}`:              `unknown MCP server "ghost"`,
		`{"name":"x","control":"root"}`:             "not one of none, read, write",
		`{"name":"x","access":{"*":"root"}}`:        `"root" is not one of read, write, full`,
		`{"name":"x","access":{"api:nope":"read"}}`: `unknown API "nope"`,
		`{}`: "name is required",
	} {
		if out, isErr := e.call("key_create", args); !isErr || !strings.Contains(out, want) {
			t.Errorf("%s: %s", args, out)
		}
	}
	out, _ = e.call("key_rotate", `{"name":"agent"}`)
	if _, ok := e.snap.Load().Keys.Lookup(plain); ok || !strings.Contains(out, `"key":"pg_`) {
		t.Errorf("rotate: %s", out)
	}
	if e.call("key_disable", `{"name":"agent"}`); e.snap.Load().Keys.Len() != 1 {
		t.Error("a disabled key is gone from the gateway")
	}
	if e.call("key_enable", `{"name":"agent"}`); e.snap.Load().Keys.Len() != 2 {
		t.Error("enabled again")
	}
	if out, isErr := e.call("key_disable", `{"name":"inline"}`); !isErr || !strings.Contains(out, "config file itself") {
		t.Errorf("inline key: %s", out)
	}
	if out, isErr := e.call("key_rotate", `{"name":"ghost"}`); !isErr || !strings.Contains(out, "no key") {
		t.Errorf("unknown key: %s", out)
	}
	if len(e.audits) != 4 {
		t.Errorf("one audit entry per change: %d", len(e.audits))
	}
}

func TestEndpointTools(t *testing.T) {
	e := newEnv(t, baseConfig)
	dir := filepath.Join(e.dir, "endpoints")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tips.yaml"), []byte("model: openai:gpt-4.1\nsystem: Be brief.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = e.reload(t.Context())
	if out, isErr := e.call("endpoint_disable", `{"name":"faq"}`); isErr || !strings.Contains(e.file("promptgate.yaml"), "disabled: true") {
		t.Errorf("disable inline: %s\n%s", out, e.file("promptgate.yaml"))
	}
	if !e.snap.Load().Config.Endpoints["faq"].Disabled {
		t.Error("reloaded")
	}
	if e.call("endpoint_enable", `{"name":"faq"}`); strings.Contains(e.file("promptgate.yaml"), "disabled") {
		t.Error("enable removes the flag")
	}
	out, isErr := e.call("endpoint_update", `{"name":"tips","model":"openai:gpt-4.1-mini","system":""}`)
	if f := e.file("endpoints/tips.yaml"); isErr || !strings.Contains(f, "gpt-4.1-mini") || strings.Contains(f, "system") {
		t.Errorf("update file endpoint: %s\n%s", out, f)
	}
	if out, isErr := e.call("endpoint_update", `{"name":"faq","template":"{{ nope }}"}`); !isErr || !strings.Contains(out, "refused") ||
		strings.Contains(e.file("promptgate.yaml"), "nope") {
		t.Errorf("an invalid change is refused and not written: %s", out)
	}
	if out, isErr := e.call("endpoint_update", `{"name":"faq"}`); !isErr || !strings.Contains(out, "nothing to change") {
		t.Errorf("empty update: %s", out)
	}
	if out, isErr := e.call("endpoint_disable", `{"name":"ghost"}`); !isErr || !strings.Contains(out, "no endpoint") {
		t.Errorf("unknown endpoint: %s", out)
	}
}

func TestPolicyTools(t *testing.T) {
	e := newEnv(t, baseConfig)
	if _, isErr := e.call("limit_set", `{"scope":"mcp","name":"docs","requests":"10/m","burst":3}`); isErr {
		t.Fatal(e.file("promptgate.yaml"))
	}
	if r, ok := e.snap.Load().Limits.MCP.For("docs"); !ok || r.Text != "10/m" || r.Burst != 3 {
		t.Errorf("limit = %+v", r)
	}
	for args, want := range map[string]string{
		`{"scope":"mcp","name":"ghost","requests":"1/s"}`: "unknown MCP server",
		`{"scope":"keys","name":"x","requests":"often"}`:  "requests",
		`{"scope":"planets","name":"x","requests":"1/s"}`: "scope must be one of",
	} {
		if out, isErr := e.call("limit_set", args); !isErr || !strings.Contains(out, want) {
			t.Errorf("%s: %s", args, out)
		}
	}
	e.call("limit_remove", `{"scope":"mcp","name":"docs"}`)
	if f := e.file("promptgate.yaml"); strings.Contains(f, "mcp: {") || strings.Contains(f, "docs: {requests") {
		t.Errorf("removed, and the empty scope with it:\n%s", f)
	}
	if out, isErr := e.call("limit_remove", `{"scope":"mcp","name":"docs"}`); !isErr || !strings.Contains(out, "no limit") {
		t.Errorf("remove twice: %s", out)
	}
	if _, isErr := e.call("budget_set", `{"scope":"keys","name":"inline","monthly_usd":20}`); isErr {
		t.Fatal(e.file("promptgate.yaml"))
	}
	if b := e.snap.Load().Config.Budgets.Keys["inline"]; b.MonthlyUSD != 20 {
		t.Errorf("budget = %+v", b)
	}
	e.call("budget_set", `{"scope":"total","daily_usd":0}`)
	if e.snap.Load().Config.Budgets.Total.DailyUSD != 0 || strings.Contains(e.file("promptgate.yaml"), "total") {
		t.Errorf("0 removes the cap and the empty entry:\n%s", e.file("promptgate.yaml"))
	}
	for args, want := range map[string]string{
		`{"scope":"total","name":"x","daily_usd":1}`: "except for total",
		`{"scope":"keys","name":"inline"}`:           "nothing to change",
	} {
		if out, isErr := e.call("budget_set", args); !isErr || !strings.Contains(out, want) {
			t.Errorf("%s: %s", args, out)
		}
	}
}
