// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// firstRun asks the two things a first start needs when start finds no
// config in a terminal — which guardrails, and the web UI or not —
// writes the config, clears the screen and lets start go on. Passing
// requests through needs nothing else: apps send their own provider key
// and the model name picks the provider. Keys, budgets, agents and the
// service stay with promptgate setup. done reports a cancelled start.
func (a *App) firstRun() (done bool, err error) {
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
	p := a.prompter()
	fmt.Fprintln(a.Out, "PromptGate needs no setup to pass requests through: apps send their own")
	fmt.Fprintln(a.Out, "provider key, and the model name picks the provider (openai:gpt-5, groq:…).")
	fmt.Fprintln(a.Out, p.dim("Two choices, then it runs. Enter takes the suggestion; Ctrl-C cancels."))
	c, err := a.askFirstRun(p)
	if err != nil {
		fmt.Fprintln(a.Out, "\nCancelled — nothing was written.")
		return true, ignoreAbort(err)
	}
	body, err := a.renderConfig(c)
	if err != nil {
		return true, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return true, err
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return true, err
	}
	// A clean screen for the overview start prints, logo included.
	fmt.Fprint(a.Out, "\033[H\033[2J")
	a.bannerShown = false
	return false, nil
}

const firstRunSteps = 2

func (a *App) askFirstRun(p *prompter) (setupChoices, error) {
	c := setupChoices{provider: a.detectProvider(), listen: a.flags.Listen, protection: config.ProtectRecommended}
	if c.listen == "" {
		c.listen = config.DefaultListen
	}
	if err := validHostPort(c.listen); err != nil {
		return c, fmt.Errorf("--listen: %w", err)
	}

	p.heading(1, firstRunSteps, "Guardrails")
	fmt.Fprintln(a.Out, p.dim("  They read every request before a provider sees it; tune them later in the config."))
	var options, notes []string
	for _, l := range config.Protections {
		options, notes = append(options, string(l)), append(notes, l.Describe())
	}
	options, notes = append(options, "choose …"), append(notes, "pick the guards one by one")
	i, err := p.pick("Guardrails", options, notes, 0)
	if err != nil {
		return c, err
	}
	if i < len(config.Protections) {
		c.protection = config.Protections[i]
	} else {
		names, abouts, on := make([]string, 0, len(config.PickGuards)), []string{}, []bool{}
		for _, g := range config.PickGuards {
			names, abouts, on = append(names, g.Name), append(abouts, g.About), append(on, g.Recommended)
		}
		if err := p.pickMany("Guardrails", names, abouts, on); err != nil {
			return c, err
		}
		c.guards = []string{} // none picked is a choice too
		for i, n := range names {
			if on[i] {
				c.guards = append(c.guards, n)
			}
		}
	}

	p.heading(2, firstRunSteps, "Web UI")
	fmt.Fprintln(a.Out, p.dim("  Requests, costs and guardrail findings in the browser — on its own port, this machine only."))
	enabled, err := p.confirm("Turn on the web UI?", false)
	c.ui = &config.UI{Enabled: &enabled}
	return c, err
}
