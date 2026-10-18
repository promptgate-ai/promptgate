// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// setupChoices is what `setup` writes, from flags or from the dialog.
type setupChoices struct {
	provider string
	apiKey   string // typed in setup; empty reads the provider's variable
	listen   string
	key      bool   // create a first pg_ key
	keyName  string // its name
}

var keyNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// wizard asks for the choices step by step; c holds the defaults.
func (a *App) wizard(p *prompter, c *setupChoices) error {
	fmt.Fprintln(a.Out, "Let's set up PromptGate. Enter accepts the "+p.dim("[default]")+"; Ctrl-C cancels.")

	p.heading(1, 4, "Default provider")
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

	p.heading(2, 4, "API key for "+pre.Label)
	if err := a.askAPIKey(p, pre, c); err != nil {
		return err
	}

	p.heading(3, 4, "Listen address")
	fmt.Fprintln(a.Out, p.dim("  127.0.0.1 accepts this machine only; 0.0.0.0 accepts the network."))
	if c.listen, err = p.ask("Address", c.listen, validHostPort); err != nil {
		return err
	}

	p.heading(4, 4, "Access key for your apps")
	if pre.Auth != catalog.AuthNone && c.apiKey == "" && a.Getenv(pre.APIKeyEnv) == "" {
		fmt.Fprintln(a.Out, "  Skipped: a pg_ key needs a server-side provider key. Create one later with `promptgate keys create`.")
		c.key = false
		return nil
	}
	fmt.Fprintln(a.Out, p.dim("  A pg_ key lets apps and agents use the server-side key without ever seeing it."))
	if c.key, err = p.confirm("Create a pg_ key?", true); err != nil || !c.key {
		return err
	}
	c.keyName, err = p.ask("Key name", c.keyName, func(s string) error {
		if !keyNameRe.MatchString(s) {
			return errors.New("use letters, digits, '.', '_' or '-'")
		}
		return nil
	})
	return err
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
