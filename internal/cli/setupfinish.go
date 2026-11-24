// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/agentcfg"
)

// finishSetup acts on the choices once the config is written: the first
// pg_ key, the agents, the service — then says what runs and what's next.
func (a *App) finishSetup(path string, c setupChoices) error {
	fmt.Fprintf(a.Out, "Wrote %s (default provider: %s, protection: %s).\n", path, c.provider, c.protection)
	if c.key {
		if err := a.createFirstKey(config.Default().KeysPath(path), c.keyName); err != nil {
			return err
		}
	}
	l, err := a.load() // what start will load: the written file, checked
	if err != nil {
		return err
	}
	url := agentcfg.ModelURL(l.cfg)
	var connected []string
	for _, r := range c.agents {
		file, err := a.connect(r, url)
		if err != nil {
			return fmt.Errorf("connect %s: %w", r.Name, err)
		}
		connected = append(connected, r.Name)
		fmt.Fprintf(a.Out, "%s now sends its requests to %s (%s).\n", r.Name, url, file)
	}
	if c.service {
		spec := serviceSpec{env: map[string]string{}}
		raw, _ := os.ReadFile(path)
		for _, name := range envRefs(string(raw)) {
			if v := a.Getenv(name); v != "" {
				spec.env[name] = v // services don't inherit the shell's environment
			}
		}
		if err := a.installService(path, spec); err != nil {
			return err
		}
		a.serviceStarted = true
	}
	return a.printNextSteps(l.cfg, c, url, connected)
}

func (a *App) printNextSteps(cfg *config.Config, c setupChoices, url string, connected []string) error {
	fmt.Fprintln(a.Out, "\nNext steps:")
	if !c.service && !a.inFirstRun {
		fmt.Fprintln(a.Out, "  promptgate start                                 # or: promptgate install (background)")
	}
	if len(connected) > 0 {
		fmt.Fprintf(a.Out, "  restart %s — new sessions go through PromptGate\n", strings.Join(connected, " and "))
	}
	if !slices.Contains(connected, "Claude Code") {
		fmt.Fprintf(a.Out, "  export ANTHROPIC_BASE_URL=%s           # Anthropic SDKs, Claude Code\n", url)
	}
	if !slices.Contains(connected, "Codex") {
		fmt.Fprintf(a.Out, "  export OPENAI_BASE_URL=%s/v1            # OpenAI SDKs, Codex\n", url)
	}
	if !cfg.UI.On() {
		return nil
	}
	ui := "http://" + displayAddr(cfg.UI.Listen) + "/"
	if cfg.UI.Mount != "" {
		ui = strings.TrimSuffix(url, "/") + cfg.UI.Mount + "/"
	}
	fmt.Fprintf(a.Out, "  web UI: %s — requests, costs and guardrail findings\n", ui)
	if store, err := a.logPath(cfg); err == nil && store != "" && c.service {
		fmt.Fprintf(a.Out, "  first sign-in: admin, password in %s\n", filepath.Join(filepath.Dir(store), initialPasswordFile))
	}
	return nil
}

// firstRun offers setup when start finds no config file in a terminal.
// It reports done when nothing is left for start to do: setup started
// the background service.
func (a *App) firstRun() (bool, error) {
	if a.configPath != "" || !a.interactive() {
		return false, nil
	}
	path, err := a.Paths.ConfigFile()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	a.banner()
	a.inFirstRun = true
	p := a.prompter()
	fmt.Fprintln(a.Out, "No config yet. Setup asks six questions, then PromptGate runs —")
	fmt.Fprintln(a.Out, "without it, the built-in defaults apply (recommended guardrails, no keys, no budget).")
	yes, err := p.confirm("Set up PromptGate now?", true)
	if err != nil || !yes {
		return false, ignoreAbort(err)
	}
	if err := a.setup(setupFlags{protection: string(config.ProtectRecommended), budget: defaultBudget}); err != nil {
		return true, err
	}
	if _, err := os.Stat(path); err != nil {
		return true, nil // cancelled: nothing to start
	}
	if a.serviceStarted {
		return true, nil
	}
	fmt.Fprintln(a.Out)
	return false, nil
}

// guardSummary names the guards every request passes, with their action:
// "secrets: mask · pii: redact · prompt_injection".
func guardSummary(g config.Guardrails) string {
	if len(g.Rules) == 0 {
		if g.IsZero() {
			return "none — promptgate setup offers ready-made protection"
		}
		return "per model, endpoint or key only"
	}
	names := make([]string, 0, len(g.Rules))
	for name := range g.Rules {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		if action, ok := g.Rules[name]["action"].(string); ok {
			names[i] += ": " + action
		}
	}
	return strings.Join(names, " · ")
}
