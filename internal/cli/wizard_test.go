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

// tty makes the harness look like a person at a terminal typing input.
func tty(h *harness, input string) {
	h.app.Terminal = func() bool { return true }
	h.app.In = strings.NewReader(input)
}

func loadWritten(t *testing.T, h *harness) *config.Config {
	t.Helper()
	cfg, _, err := config.Load(config.Options{Path: h.configPath(), Getenv: h.app.Getenv})
	if err != nil {
		t.Fatalf("written config invalid: %v\n%s", err, h.out)
	}
	return cfg
}

// guardActions lists the global guards with their action ("-" for the
// guard's default), sorted.
func guardActions(cfg *config.Config) string {
	var out []string
	for name, r := range cfg.Guardrails.Rules {
		a, ok := r["action"].(string)
		if !ok {
			a = "-"
		}
		out = append(out, name+":"+a)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestWizardTypedKey(t *testing.T) {
	h := newHarness(t, map[string]string{"NO_COLOR": "1"})
	// provider by name (after a bad pick), typed key with a $, strict
	// protection, a pg_ key with a custom name (after bad answers), a
	// budget (after a bad one); no agents found; no service.
	tty(h, "99\ngroq\ngsk_se$cret\nstrict\nmaybe\ny\nbad name\nlaptop\n-3\n15\n\n")
	if code := h.run("setup", "--listen", "127.0.0.1:9000"); code != 0 {
		t.Fatalf("setup: %s %s", h.out, h.err)
	}
	out := h.out.String()
	for _, want := range []string{"|  _ \\", "[1/6] Default provider", "enter a number from 1 to", "groq",
		"$GROQ_API_KEY is not set", "[3/6] Protection", "please answer y or n", "use letters, digits",
		"a whole number of dollars", "No Claude Code or Codex found", "[6/6] Background service",
		`Created key "laptop"`, "default provider: groq, protection: strict", "promptgate start",
		"export ANTHROPIC_BASE_URL=http://127.0.0.1:9000"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\033[") {
		t.Error("NO_COLOR must suppress colours")
	}
	cfg := loadWritten(t, h)
	if cfg.DefaultProvider != "groq" || cfg.Server.Listen != "127.0.0.1:9000" || cfg.Providers["groq"].APIKey != "gsk_se$cret" {
		t.Errorf("config = %+v %+v", cfg.Server, cfg.Providers)
	}
	b, _ := os.ReadFile(h.configPath())
	for _, want := range []string{"keep this file private", "protection: strict", "  secrets: {}", "roles: [user, tool]",
		`"*": { daily_usd: 15 }`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(out, "gsk_se") {
		t.Error("typed key must be stored, never echoed")
	}
}

func TestWizardEnvKeyAndDefaults(t *testing.T) {
	h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-env"})
	// every default: detected provider, key from env, recommended, pg_
	// key "default" with $20, no agents, no service
	tty(h, "\n\n\n\n\n\n\n")
	if code := h.run("setup"); code != 0 {
		t.Fatalf("setup: %s", h.err)
	}
	if !strings.Contains(h.out.String(), "✓ $OPENAI_API_KEY set") || !strings.Contains(h.out.String(), `Created key "default"`) ||
		!strings.Contains(h.out.String(), "\033[36m") {
		t.Errorf("out:\n%s", h.out)
	}
	cfg := loadWritten(t, h)
	if cfg.DefaultProvider != "openai" || cfg.Providers["openai"].APIKey != "sk-env" || cfg.Server.Listen != config.DefaultListen {
		t.Errorf("config = %+v", cfg.Providers["openai"])
	}
	if g := guardActions(cfg); g != "commands:- pii:redact prompt_injection:- secrets:mask token_saver:-" {
		t.Errorf("recommended guardrails = %s", g)
	}
	if b, ok := cfg.Budgets.Keys["*"]; !ok || b.DailyUSD != 20 {
		t.Errorf("budget = %+v", cfg.Budgets.Keys)
	}
}

func TestWizardSkipsKeyWithoutServerKey(t *testing.T) {
	h := newHarness(t, nil)
	tty(h, "anthropic\n\noff\n\n") // no key typed: step 4 is skipped
	if code := h.run("setup"); code != 0 || !strings.Contains(h.out.String(), "Skipped: a pg_ key needs") {
		t.Fatalf("code=%d\n%s", code, h.out)
	}
	if cfg := loadWritten(t, h); guardActions(cfg) != "" || len(cfg.Budgets.Keys) != 0 {
		t.Errorf("off / no key: guardrails %s, budgets %+v", guardActions(cfg), cfg.Budgets.Keys)
	}
	h = newHarness(t, nil)
	tty(h, "ollama\nlog\ny\n\n0\n\n") // no key needed, pg_ key still offered, no budget
	if code := h.run("setup"); code != 0 || !strings.Contains(h.out.String(), "Not needed.") ||
		!strings.Contains(h.out.String(), `Created key "default"`) {
		t.Fatalf("ollama: code=%d\n%s", code, h.out)
	}
	if cfg := loadWritten(t, h); guardActions(cfg) != "commands:log pii:log prompt_injection:log secrets:log token_saver:log" || len(cfg.Budgets.Keys) != 0 {
		t.Errorf("log level / budget 0: %s %+v", guardActions(cfg), cfg.Budgets.Keys)
	}
}

func TestWizardOverwriteAndCancel(t *testing.T) {
	h := newHarness(t, nil)
	tty(h, "openai\n") // input ends mid-dialog
	if code := h.run("setup"); code != 0 || !strings.Contains(h.out.String(), "nothing was written") {
		t.Fatalf("cancel: code=%d %s", code, h.out)
	}
	if _, err := os.Stat(h.configPath()); !os.IsNotExist(err) {
		t.Fatal("cancelled setup wrote a file")
	}
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(h.configPath(), []byte("version: 1\n"), 0o600)
	tty(h, "\n")
	if code := h.run("setup"); code != 0 || !strings.Contains(h.out.String(), "Kept the existing config") {
		t.Fatalf("keep: code=%d %s", code, h.out)
	}
	tty(h, "y\nmistral\n\n\n\n")
	if code := h.run("setup"); code != 0 || loadWritten(t, h).DefaultProvider != "mistral" {
		t.Fatalf("overwrite: code=%d %s", code, h.out)
	}
}

func TestSetupYesAsksNothing(t *testing.T) {
	h := newHarness(t, map[string]string{"GROQ_API_KEY": "gsk_x"})
	tty(h, "") // any question would hit end of input
	if code := h.run("setup", "--yes", "--no-key"); code != 0 || strings.Contains(h.out.String(), "[1/6]") ||
		!strings.Contains(h.out.String(), "|_|") || !strings.Contains(h.out.String(), "default provider: groq, protection: recommended") {
		t.Fatalf("code=%d %s %s", code, h.out, h.err)
	}
	if cfg := loadWritten(t, h); !strings.Contains(guardActions(cfg), "secrets:mask") || len(cfg.Budgets.Keys) != 0 {
		t.Errorf("--yes: guardrails %s, budget without a key %+v", guardActions(cfg), cfg.Budgets.Keys)
	}
	for _, bad := range [][]string{{"--protection", "paranoid"}, {"--budget", "-1"}, {"--connect", "vim"}, {"--listen", "nope"}} {
		if code := h.run(append([]string{"setup", "--yes", "--force"}, bad...)...); code == 0 {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestBannerOnlyInTerminal(t *testing.T) {
	h := newHarness(t, nil)
	h.run("version")
	if strings.Contains(h.out.String(), "|_|") {
		t.Error("banner printed to a non-terminal")
	}
	h.app.Terminal = func() bool { return true }
	for _, args := range [][]string{{"version"}, {"info"}, {}, {"help"}, {"keys", "--help"}, {"help", "update"}} {
		if h.run(args...); !strings.Contains(h.out.String(), "the self-hosted AI gateway") {
			t.Errorf("%v: no banner:\n%s", args, h.out)
		}
	}
	if h.run("--help"); strings.Count(h.out.String(), "· the self-hosted AI gateway") != 1 {
		t.Errorf("--help: logo not shown exactly once:\n%s", h.out)
	}
	if h.run("info", "--json"); strings.Contains(h.out.String(), "|_|") {
		t.Error("--json must stay machine-readable")
	}
}

// TestEveryProtectionStarts: each level setup writes must pass what
// start checks (validate builds the guardrails as start does).
func TestEveryProtectionStarts(t *testing.T) {
	for _, p := range config.Protections {
		h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-1"})
		if code := h.run("setup", "--yes", "--protection", string(p)); code != 0 {
			t.Fatalf("%s: %s", p, h.err)
		}
		if code := h.run("validate"); code != 0 {
			t.Errorf("%s: %s", p, h.err)
		}
	}
}
