// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
)

const greet = `endpoints:
  greet:
    model: mock-1
    template: "Say hi to {{ name }}"
    variables: { name: {} }
`

func TestEndpointHistoryAndDiff(t *testing.T) {
	h := newHarness(t, nil)
	_, stop := gateway(t, h, greet)
	stop()
	_, stop = gateway(t, h, strings.Replace(greet, "Say hi to", "Greet", 1))
	stop()
	if code := h.run("endpoints", "history", "greet"); code != 0 {
		t.Fatal(h.err)
	}
	if lines := strings.Split(strings.TrimSpace(h.out.String()), "\n"); len(lines) != 3 {
		t.Fatalf("history:\n%s", h.out)
	}
	if code := h.run("endpoints", "diff", "greet"); code != 0 {
		t.Fatal(h.err)
	}
	out := h.out.String()
	if !strings.Contains(out, "- template: Say hi to {{ name }}") || !strings.Contains(out, "+ template: Greet {{ name }}") ||
		!strings.Contains(out, "  model: mock-1") {
		t.Errorf("diff:\n%s", out)
	}
	if code := h.run("endpoints", "diff", "greet", "zzz"); code != 1 || !strings.Contains(h.err.String(), `no version "zzz"`) {
		t.Errorf("unknown version: %s", h.err)
	}
	if code := h.run("endpoints", "history", "nope"); code != 1 {
		t.Error("unknown endpoint has no history")
	}
}

func TestReplay(t *testing.T) {
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "logging: { bodies: true }\n")
	post(t, addr, `{"model":"mock-1","messages":[{"role":"user","content":"hi ZEBRA-4471"}]}`)
	stop()
	// The request content is encrypted in the log; replay still reads it.
	l, _ := h.app.load()
	db, _ := h.app.logPath(l.cfg)
	for _, f := range []string{db, db + "-wal"} {
		if raw, err := os.ReadFile(f); err == nil && strings.Contains(string(raw), "ZEBRA-4471") {
			t.Fatalf("%s holds the request content in plain text", f)
		}
	}
	h.run("logs", "--json", "-n", "1")
	var row jsonRow
	if err := json.Unmarshal(h.out.Bytes(), &row); err != nil || row.ID == 0 {
		t.Fatalf("logs: %s", h.out)
	}
	id := strconv.FormatInt(row.ID, 10)
	if code := h.run("replay", id, "--provider-key", "sk-client"); code != 0 {
		t.Fatalf("replay: %s", h.err)
	}
	if out := h.out.String(); !regexp.MustCompile(`original\s+#\d+\s+200\s+openai/`).MatchString(out) ||
		!regexp.MustCompile(`replay\s+200\s+openai/`).MatchString(out) || !strings.Contains(out, "lorem") {
		t.Errorf("replay output:\n%s", out)
	}
	if code := h.run("replay", id, "--model", "groq:other", "--json", "--provider-key", "gsk_client"); code != 0 || !strings.Contains(h.out.String(), `"provider":"groq"`) {
		t.Errorf("replay --model: %s %s", h.out, h.err)
	}
	// logs show decrypts the same content.
	if code := h.run("logs", "show", id); code != 0 || !strings.Contains(h.out.String(), "Sent to the provider:") ||
		!strings.Contains(h.out.String(), "ZEBRA-4471") || !strings.Contains(h.out.String(), "Answer:") {
		t.Errorf("logs show: %d %s %s", code, h.out, h.err)
	}
	var shown jsonDetail
	if h.run("logs", "show", id, "--json"); json.Unmarshal(h.out.Bytes(), &shown) != nil || shown.Content != "shown" ||
		!strings.Contains(shown.Request, "ZEBRA-4471") || shown.ID != row.ID {
		t.Errorf("logs show --json: %s", h.out)
	}
	// Another secret key: the row, not the content.
	_ = os.WriteFile(filepath.Join(filepath.Dir(h.configPath()), "secret.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n"), 0o600)
	if code := h.run("logs", "show", id); code != 0 || strings.Contains(h.out.String(), "ZEBRA-4471") ||
		!strings.Contains(h.out.String(), "different secret key") {
		t.Errorf("logs show with another key: %d %s %s", code, h.out, h.err)
	}
	if code := h.run("replay", "999"); code != 1 || !strings.Contains(h.err.String(), "no logged request") {
		t.Errorf("unknown id: %s", h.err)
	}
}

func TestReplayNeedsBodies(t *testing.T) {
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "")
	post(t, addr, `{"model":"mock-1"}`)
	stop()
	if code := h.run("replay", "1"); code != 1 || !strings.Contains(h.err.String(), "logging.bodies") {
		t.Errorf("without bodies: %d %s", code, h.err)
	}
}

func TestEval(t *testing.T) {
	h := newHarness(t, nil)
	_, stop := gateway(t, h, greet)
	stop()
	dir := filepath.Join(filepath.Dir(h.configPath()), "evals")
	_ = os.MkdirAll(dir, 0o700)
	evals := `cases:
  - name: answers
    variables: { name: Ada }
    expect: { contains: ["` + mockWord(t, h) + `"], max_latency: 5s }
  - name: wants more
    variables: { name: Bo }
    expect: { contains: [never-said], max_output_tokens: 1 }
  - name: bad input
    variables: { nope: 1 }
    expect: { status: 400, contains: ["not a variable"] }
`
	if err := os.WriteFile(filepath.Join(dir, "greet.yaml"), []byte(evals), 0o600); err != nil {
		t.Fatal(err)
	}
	code := h.run("eval", "greet", "--provider-key", "sk-client")
	out := h.out.String()
	if code != 1 || !strings.Contains(out, "PASS  answers") || !strings.Contains(out, "FAIL  wants more") ||
		!strings.Contains(out, `missing "never-said"`) || !strings.Contains(out, "output tokens, max 1") ||
		!strings.Contains(out, "PASS  bad input") || !strings.Contains(out, "2/3 passed") || !strings.Contains(h.err.String(), "below --min-pass") {
		t.Errorf("eval %d:\n%s\n%s", code, out, h.err)
	}
	if code := h.run("eval", "greet", "--min-pass", "0.6", "--json", "--provider-key", "sk-client"); code != 0 || !strings.Contains(h.out.String(), `"passed":2`) {
		t.Errorf("min-pass / json: %d %s %s", code, h.out, h.err)
	}
	if code := h.run("eval", "nope"); code != 1 {
		t.Error("unknown endpoint")
	}
}

// mockWord is a word the mock model's answers contain.
func mockWord(t *testing.T, _ *harness) string {
	t.Helper()
	return strings.TrimSpace(mockllm.Token)
}
