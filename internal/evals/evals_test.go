// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package evals

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "e.yaml")
		_ = os.WriteFile(p, []byte(s), 0o600)
		return p
	}
	cases, err := Read(write("cases:\n  - variables: {body: hi}\n    expect: {contains: [hi]}\n  - name: two\n"))
	if err != nil || len(cases) != 2 || cases[0].Name != "case 1" || cases[1].Name != "two" {
		t.Fatalf("%+v %v", cases, err)
	}
	for _, bad := range []string{"cases: []\n", "nope: 1\n", "cases:\n  - expect: {matches: '['}\n"} {
		if _, err := Read(write(bad)); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
	if _, err := Read(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("missing file")
	}
	if got := Path("/etc/pg/promptgate.yaml", "ticket"); got != filepath.Join("/etc/pg", "evals", "ticket.yaml") {
		t.Errorf("path %s", got)
	}
	b, _ := Case{Variables: map[string]any{"a": 1}, Messages: []map[string]any{{"role": "user"}}}.Body()
	if string(b) != `{"messages":[{"role":"user"}],"variables":{"a":1}}` {
		t.Errorf("body %s", b)
	}
}

func TestCheck(t *testing.T) {
	e := Expect{Contains: []string{"Printer"}, NotContains: []string{"sorry"}, Matches: `^\- `,
		MaxLatency: config.Duration(time.Second), MaxOutputTokens: 10}
	if p := e.Check(Outcome{Status: 200, Answer: "- the printer is on fire", Latency: time.Millisecond, Output: 5}); len(p) != 0 {
		t.Errorf("pass: %v", p)
	}
	p := e.Check(Outcome{Status: 502, Answer: "Sorry", Latency: 2 * time.Second, Output: 11})
	if len(p) != 6 || !strings.Contains(strings.Join(p, "|"), "status 502, want 200") {
		t.Errorf("fails: %v", p)
	}
}

func TestAnswerText(t *testing.T) {
	for body, want := range map[string]string{
		`{"choices":[{"message":{"content":"hi"}}]}`:                          "hi",
		`{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}`: "ab",
		`{"error":{"message":"rate limited"}}`:                                "rate limited",
		`nope`:                                                                "",
	} {
		if got := AnswerText([]byte(body)); got != want {
			t.Errorf("%s: %q", body, got)
		}
	}
}

func TestReplay(t *testing.T) {
	row := store.Row{Route: "/gw/{endpoint}", Provider: "openai", Model: "gpt-4o"}
	path, body, err := Replay(row, []byte(`{"model":"x","stream":true,"messages":[]}`), "")
	if err != nil || path != "/v1/chat/completions" || !strings.Contains(string(body), `"model":"openai:gpt-4o"`) || !strings.Contains(string(body), `"stream":false`) {
		t.Errorf("%s %s %v", path, body, err)
	}
	if _, body, _ := Replay(store.Row{Route: "/v1/messages"}, []byte(`{"model":"x"}`), "fast"); !strings.Contains(string(body), `"model":"fast"`) {
		t.Errorf("override: %s", body)
	}
	if _, _, err := Replay(row, []byte("not json"), ""); err == nil {
		t.Error("not JSON")
	}
	mcpRow := store.Row{ID: 9, Route: "tools/call", Provider: "github", Model: "get_issue", Surface: "mcp"}
	if _, _, err := Replay(mcpRow, []byte(`{"name":"x"}`), ""); err == nil || !strings.Contains(err.Error(), "MCP gateway") {
		t.Errorf("an MCP row must not be replayed as a model request: %v", err)
	}
}
