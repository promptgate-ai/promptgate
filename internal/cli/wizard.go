// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/agentcfg"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// setupChoices is what `setup` writes, from flags or from the dialog.
type setupChoices struct {
	provider   string
	apiKey     string // typed in setup; empty reads the provider's variable
	listen     string
	protection config.Protection
	key        bool   // create a first pg_ key
	keyName    string // its name
	budget     int    // daily USD per pg_ key; 0 = none
	agents     []agentcfg.Route
	service    bool       // install and start the background service
	guards     []string   // picked one by one instead of a protection level
	ui         *config.UI // written when the first start asked about the web UI
}

var keyNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

const wizardSteps = 6

// wizard asks for the choices step by step; c holds the defaults.
func (a *App) wizard(p *prompter, c *setupChoices) error {
	fmt.Fprintln(a.Out, "Let's set up PromptGate. Enter accepts the "+p.dim("[default]")+"; Ctrl-C cancels.")

	p.heading(1, wizardSteps, "Default provider")
	fmt.Fprintln(a.Out, p.dim("  Requests go here unless the model name picks another (e.g. groq:llama-3.3-70b)."))
	names := a.Catalog.Names()
	notes, def := make([]string, len(names)), 0
	for i, n := range names {
		pre, _ := a.Catalog.Get(n)
		notes[i] = pre.Label + " — " + a.keyNote(pre)
		if n == c.provider {
			def = i
		}
	}
	i, err := p.choose("Provider", names, notes, def)
	if err != nil {
		return err
	}
	c.provider = names[i]
	pre, _ := a.Catalog.Get(c.provider)

	p.heading(2, wizardSteps, "API key for "+pre.Label)
	if err := a.askAPIKey(p, pre, c); err != nil {
		return err
	}

	p.heading(3, wizardSteps, "Protection")
	fmt.Fprintln(a.Out, p.dim("  Guardrails read every request before a provider sees it. You can tune them later in the config."))
	levels, levelNotes := make([]string, len(config.Protections)), make([]string, len(config.Protections))
	for i, l := range config.Protections {
		levels[i], levelNotes[i] = string(l), l.Describe()
	}
	if i, err = p.choose("Protection", levels, levelNotes, 0); err != nil {
		return err
	}
	c.protection = config.Protections[i]

	p.heading(4, wizardSteps, "Access key for your apps")
	if err := a.askAccessKey(p, pre, c); err != nil {
		return err
	}

	p.heading(5, wizardSteps, "Coding agents")
	if err := a.askAgents(p, c); err != nil {
		return err
	}

	p.heading(6, wizardSteps, "Background service")
	fmt.Fprintln(a.Out, p.dim("  Starts PromptGate at login and keeps it running — connected agents need it."))
	c.service, err = p.confirm("Run PromptGate in the background?", len(c.agents) > 0)
	return err
}

func (a *App) askAccessKey(p *prompter, pre catalog.Preset, c *setupChoices) error {
	if pre.Auth != catalog.AuthNone && c.apiKey == "" && a.Getenv(pre.APIKeyEnv) == "" {
		fmt.Fprintln(a.Out, "  Skipped: a pg_ key needs a server-side provider key. Create one later with `promptgate keys create`.")
		c.key = false
		return nil
	}
	fmt.Fprintln(a.Out, p.dim("  A pg_ key lets apps and agents use the server-side key without ever seeing it."))
	var err error
	if c.key, err = p.confirm("Create a pg_ key?", true); err != nil || !c.key {
		return err
	}
	if c.keyName, err = p.ask("Key name", c.keyName, func(s string) error {
		if !keyNameRe.MatchString(s) {
			return errors.New("use letters, digits, '.', '_' or '-'")
		}
		return nil
	}); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, p.dim("  Requests with your own provider key or subscription don't count against it."))
	b, err := p.ask("Daily budget per pg_ key in USD (0 = none)", strconv.Itoa(c.budget), func(s string) error {
		if n, err := strconv.Atoi(s); err != nil || n < 0 {
			return errors.New("a whole number of dollars, 0 for none")
		}
		return nil
	})
	c.budget, _ = strconv.Atoi(b)
	return err
}

// askAgents offers to route each coding agent found on this machine.
func (a *App) askAgents(p *prompter, c *setupChoices) error {
	found := false
	for _, r := range agentcfg.Routes {
		if !r.Installed(a.agentEnv(), a.lookPath) {
			continue
		}
		found = true
		fmt.Fprintln(a.Out, p.dim("  "+r.Name+": "+r.Note))
		def := r.Slug() != "codex" || a.Getenv("OPENAI_API_KEY") != ""
		yes, err := p.confirm("Send "+r.Name+" through PromptGate?", def)
		if err != nil {
			return err
		}
		if yes {
			c.agents = append(c.agents, r)
		}
	}
	if !found {
		fmt.Fprintln(a.Out, "  No Claude Code or Codex found. Later: promptgate connect claude-code (or codex).")
	}
	return nil
}

func (a *App) askAPIKey(p *prompter, pre catalog.Preset, c *setupChoices) error {
	switch {
	case pre.Auth == catalog.AuthNone:
		fmt.Fprintln(a.Out, "  Not needed.")
		return nil
	case a.Getenv(pre.APIKeyEnv) != "":
		use, err := p.confirm("Use $"+pre.APIKeyEnv+" from the environment?", true)
		if err != nil || use {
			return err
		}
	default:
		fmt.Fprintf(a.Out, "  $%s is not set. Paste the key to store it in the config file (readable only by you),\n  or press Enter and set $%s before `promptgate start`.\n", pre.APIKeyEnv, pre.APIKeyEnv)
	}
	key, err := p.password("API key " + p.dim("(hidden)"))
	c.apiKey = key
	return err
}

// keyNote says whether a provider's key is available.
func (a *App) keyNote(pre catalog.Preset) string {
	switch {
	case pre.Auth == catalog.AuthNone:
		return "no key needed"
	case a.Getenv(pre.APIKeyEnv) != "":
		return "✓ $" + pre.APIKeyEnv + " set"
	}
	return "$" + pre.APIKeyEnv
}

func validHostPort(s string) error {
	_, port, err := net.SplitHostPort(s)
	if n, perr := strconv.Atoi(port); err != nil || perr != nil || n < 1 || n > 65535 {
		return errors.New("use host:port, e.g. 127.0.0.1:7878")
	}
	return nil
}
