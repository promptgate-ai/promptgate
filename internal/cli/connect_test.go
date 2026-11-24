// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func (h *harness) claudeSettings() string { return filepath.Join(h.home, ".claude", "settings.json") }

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestConnectAndDisconnect(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("setup", "--yes", "--no-key", "--listen", "127.0.0.1:9100"); code != 0 {
		t.Fatal(h.err.String())
	}
	if err := os.MkdirAll(filepath.Dir(h.claudeSettings()), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := `{"model":"opus","env":{"DEBUG":"1"}}`
	_ = os.WriteFile(h.claudeSettings(), []byte(orig), 0o600)

	if code := h.run("connect", "claude-code"); code != 0 || !strings.Contains(h.out.String(), "Claude Code now sends its requests to http://127.0.0.1:9100") {
		t.Fatalf("connect: %d %s %s", code, h.out, h.err)
	}
	got := readFile(t, h.claudeSettings())
	if !strings.Contains(got, `"ANTHROPIC_BASE_URL": "http://127.0.0.1:9100"`) || !strings.Contains(got, `"DEBUG": "1"`) {
		t.Errorf("settings:\n%s", got)
	}
	if b := readFile(t, h.claudeSettings()+backupSuffix); b != orig {
		t.Errorf("backup = %s", b)
	}
	h.run("connect", "claude-code") // a second connect keeps the first backup
	if b := readFile(t, h.claudeSettings()+backupSuffix); b != orig {
		t.Errorf("backup overwritten: %s", b)
	}

	if code := h.run("disconnect", "claude-code"); code != 0 || !strings.Contains(h.out.String(), "directly again") {
		t.Fatalf("disconnect: %d %s", code, h.out)
	}
	if got := readFile(t, h.claudeSettings()); strings.Contains(got, "ANTHROPIC_BASE_URL") || !strings.Contains(got, `"DEBUG": "1"`) {
		t.Errorf("after disconnect:\n%s", got)
	}
	if h.run("disconnect", "claude-code"); !strings.Contains(h.out.String(), "doesn't send its requests") {
		t.Errorf("second disconnect: %s", h.out)
	}
	if code := h.run("connect", "vim"); code == 0 || !strings.Contains(h.err.String(), "claude-code, codex") {
		t.Errorf("unknown agent: %d %s", code, h.err)
	}
}

func TestWizardConnectsAgentsAndInstallsService(t *testing.T) {
	f := &fakeManager{}
	spec := useFake(t, f)
	// The UI stays on (setup doesn't bind it), so the sign-in hint shows.
	h := newHarness(t, map[string]string{"ANTHROPIC_API_KEY": "sk-ant-env", "NO_COLOR": "1", config.EnvUI: "127.0.0.1:7879"})
	_ = os.MkdirAll(filepath.Join(h.home, ".claude"), 0o700) // Claude Code is installed
	_ = os.MkdirAll(filepath.Join(h.home, ".codex"), 0o700)  // so is Codex, without an OpenAI key
	// anthropic, key from env, recommended, no pg_ key, Claude Code yes,
	// Codex default (no), service default (yes: an agent is connected)
	tty(h, "anthropic\n\n\nn\n\n\n\n")
	if code := h.run("setup"); code != 0 {
		t.Fatalf("setup: %s %s", h.out, h.err)
	}
	out := h.out.String()
	for _, want := range []string{"Send Claude Code through PromptGate? [Y/n]", "Send Codex through PromptGate? [y/N]",
		"Claude Code now sends its requests to http://127.0.0.1:7878", "PromptGate is running as a service",
		"restart Claude Code", "export OPENAI_BASE_URL", "first sign-in: admin, password in"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "export ANTHROPIC_BASE_URL") || strings.Contains(out, "\n  promptgate start") {
		t.Errorf("connected agent / running service still told to set up by hand:\n%s", out)
	}
	if !strings.Contains(readFile(t, h.claudeSettings()), "http://127.0.0.1:7878") {
		t.Error("Claude Code not connected")
	}
	if _, err := os.Stat(filepath.Join(h.home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Error("Codex connected though declined")
	}
	if !slices.Equal(f.calls, []string{"install", "start"}) || spec.env["ANTHROPIC_API_KEY"] != "sk-ant-env" {
		t.Errorf("service: calls %v, env %v", f.calls, spec.env)
	}

	// Removing the service leaves Claude Code pointing at nothing: say so.
	h.app.Terminal = func() bool { return false }
	if code := h.run("uninstall"); code != 0 || !strings.Contains(h.out.String(), "Undo: promptgate disconnect claude-code") {
		t.Errorf("uninstall: %d %s", code, h.out)
	}
	tty(h, "\n")
	if h.run("uninstall"); strings.Contains(readFile(t, h.claudeSettings()), "ANTHROPIC_BASE_URL") {
		t.Errorf("uninstall in a terminal didn't route back:\n%s", h.out)
	}
}

func TestStartWithoutConfigRunsSetup(t *testing.T) {
	useFake(t, &fakeManager{})
	h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-env"})
	_ = os.MkdirAll(filepath.Join(h.home, ".claude"), 0o700)
	// yes to setup, then every default: the service is installed, so start
	// has nothing left to do and returns.
	tty(h, "\n\n\n\n\n\n\n\n\n")
	if code := h.run("start"); code != 0 {
		t.Fatalf("start: %s %s", h.out, h.err)
	}
	if out := h.out.String(); !strings.Contains(out, "No config yet") || !strings.Contains(out, "PromptGate is running as a service") ||
		strings.Count(out, "the self-hosted AI gateway") != 1 || strings.Contains(out, "promptgate start ") {
		t.Errorf("out (one banner, no hint to start what runs):\n%s", out)
	}
	if cfg := loadWritten(t, h); !strings.Contains(guardActions(cfg), "secrets:mask") {
		t.Errorf("guardrails = %s", guardActions(cfg))
	}
	tty(h, "n\n") // a config exists now: no question
	_ = os.Remove(h.configPath())
	if code := h.run("start", "--ui", "off", "--listen", "not-an-address"); !strings.Contains(h.out.String(), "Set up PromptGate now?") {
		t.Errorf("declined: %d %s %s", code, h.out, h.err)
	}
}

func TestGuardSummary(t *testing.T) {
	for want, g := range map[string]config.Guardrails{
		"none — promptgate setup offers ready-made protection": {},
		"per model, endpoint or key only":                      {Keys: map[string]config.GuardRules{"ci": {"secrets": {}}}},
		"pii: redact · prompt_injection · secrets: mask": {Rules: config.GuardRules{
			"secrets": {"action": "mask"}, "pii": {"action": "redact"}, "prompt_injection": {}}},
	} {
		if got := guardSummary(g); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
