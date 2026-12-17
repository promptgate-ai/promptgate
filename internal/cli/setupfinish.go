// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"maps"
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
		if err := a.installService(path, a.serviceSpecFor(path)); err != nil {
			return err
		}
		a.serviceStarted = true
	}
	return a.printNextSteps(l.cfg, c, url, connected)
}

// serviceSpecFor copies the variables the config at path uses into the
// service: services don't inherit the shell's environment.
func (a *App) serviceSpecFor(path string) serviceSpec {
	spec := serviceSpec{env: map[string]string{}}
	raw, _ := os.ReadFile(path)
	for _, name := range envRefs(string(raw)) {
		if v := a.Getenv(name); v != "" {
			spec.env[name] = v
		}
	}
	return spec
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
	fmt.Fprintf(a.Out, "  more settings: promptgate config set <path> <value>, or build a config at %s\n", configGeneratorURL)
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
		var how []string
		if action, ok := g.Rules[name]["action"].(string); ok {
			how = append(how, action)
		}
		// Actions per role: "prompt_injection: user block, tool mask".
		if roles, ok := g.Rules[name]["roles"].(config.GuardRule); ok {
			for _, r := range slices.Sorted(maps.Keys(roles)) {
				how = append(how, fmt.Sprintf("%s %v", r, roles[r]))
			}
		}
		if len(how) > 0 {
			names[i] += ": " + strings.Join(how, ", ")
		}
	}
	return strings.Join(names, " · ")
}
