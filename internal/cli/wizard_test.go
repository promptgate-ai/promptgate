// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"os"
	"path/filepath"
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

func TestWizardTypedKey(t *testing.T) {
	h := newHarness(t, map[string]string{"NO_COLOR": "1"})
	// provider by name (after a bad pick), typed key with a $, a bad then
	// a good address, a pg_ key with a custom name (after a bad answer).
	tty(h, "99\ngroq\ngsk_se$cret\nnope\n127.0.0.1:9000\nmaybe\ny\nbad name\nlaptop\n")
	if code := h.run("setup"); code != 0 {
		t.Fatalf("setup: %s %s", h.out, h.err)
	}
	out := h.out.String()
	for _, want := range []string{"|  _ \\", "[1/4] Default provider", "enter a number from 1 to", "groq",
		"$GROQ_API_KEY is not set", "use host:port", "please answer y or n", "use letters, digits",
		`Created key "laptop"`, "default provider: groq"} {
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
	if !strings.Contains(string(b), "keep this file private") || strings.Contains(out, "gsk_se") {
		t.Errorf("typed key must be stored, never echoed:\n%s", b)
	}
}

func TestWizardEnvKeyAndDefaults(t *testing.T) {
	h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-env"})
	tty(h, "\n\n\nn\n") // detected provider, key from env, default address, no pg_ key
	if code := h.run("setup"); code != 0 {
		t.Fatalf("setup: %s", h.err)
	}
	if !strings.Contains(h.out.String(), "✓ $OPENAI_API_KEY set") || strings.Contains(h.out.String(), "Created key") ||
		!strings.Contains(h.out.String(), "\033[36m") {
		t.Errorf("out:\n%s", h.out)
	}
	if cfg := loadWritten(t, h); cfg.DefaultProvider != "openai" || cfg.Providers["openai"].APIKey != "sk-env" ||
		cfg.Server.Listen != config.DefaultListen {
		t.Errorf("config = %+v", cfg.Providers["openai"])
	}
}

func TestWizardSkipsKeyWithoutServerKey(t *testing.T) {
	h := newHarness(t, nil)
	tty(h, "anthropic\n\n\n") // no key typed: step 4 is skipped
	if code := h.run("setup"); code != 0 || !strings.Contains(h.out.String(), "Skipped: a pg_ key needs") {
		t.Fatalf("code=%d\n%s", code, h.out)
	}
	h = newHarness(t, nil)
	tty(h, "ollama\n\ny\n\n") // no key needed, pg_ key still offered
	if code := h.run("setup"); code != 0 || !strings.Contains(h.out.String(), "Not needed.") ||
		!strings.Contains(h.out.String(), `Created key "default"`) {
		t.Fatalf("ollama: code=%d\n%s", code, h.out)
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
	tty(h, "y\nmistral\n\n\n")
	if code := h.run("setup"); code != 0 || loadWritten(t, h).DefaultProvider != "mistral" {
		t.Fatalf("overwrite: code=%d %s", code, h.out)
	}
}

func TestSetupYesAsksNothing(t *testing.T) {
	h := newHarness(t, map[string]string{"GROQ_API_KEY": "gsk_x"})
	tty(h, "") // any question would hit end of input
	if code := h.run("setup", "--yes", "--no-key"); code != 0 || strings.Contains(h.out.String(), "[1/4]") ||
		!strings.Contains(h.out.String(), "|_|") || !strings.Contains(h.out.String(), "default provider: groq") {
		t.Fatalf("code=%d %s %s", code, h.out, h.err)
	}
}

func TestBannerOnlyInTerminal(t *testing.T) {
	h := newHarness(t, nil)
	h.run("version")
	if strings.Contains(h.out.String(), "|_|") {
		t.Error("banner printed to a non-terminal")
	}
	h.app.Terminal = func() bool { return true }
	for _, args := range [][]string{{"version"}, {"info"}} {
		if h.run(args...); !strings.Contains(h.out.String(), "the self-hosted AI gateway") {
			t.Errorf("%v: no banner:\n%s", args, h.out)
		}
	}
	if h.run("info", "--json"); strings.Contains(h.out.String(), "|_|") {
		t.Error("--json must stay machine-readable")
	}
}
