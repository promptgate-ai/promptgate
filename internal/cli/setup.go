// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/agentcfg"
)

//go:embed templates/promptgate.yaml.tmpl
var configTemplate string

var tmpl = template.Must(template.New("config").Parse(configTemplate))

func newValidateCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "validate",
		Short: "Check the config file and print problems",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			// Build what start builds: aliases, guardrails and endpoint
			// templates are only checked there.
			if _, err := app.buildSnapshot(l.cfg); err != nil {
				return err
			}
			where := l.path
			if !l.src.Loaded {
				where = "built-in defaults (no config file)"
			}
			_, err = fmt.Fprintf(app.Out, "OK — %s\n", where)
			return err
		},
	}
}

func newSetupCommand(app *App) *cobra.Command {
	var f setupFlags
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Write a config file, connect your coding agents and start PromptGate",
		Long: "setup writes a commented promptgate.yaml to the OS config directory\n" +
			"(or --config). In a terminal it asks six questions: provider, its API key,\n" +
			"protection, a first pg_ key with a daily budget, which coding agents to send\n" +
			"through PromptGate, and whether to run it in the background. With --yes, or\n" +
			"without a terminal, it asks nothing: the provider is --provider, otherwise the\n" +
			"first one whose API key is in the environment, otherwise openai; protection is\n" +
			"--protection (recommended); a first pg_ key named \"default\" is created when\n" +
			"that key is found; agents are connected with --connect only.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return app.setup(f)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&f.force, "force", false, "overwrite an existing config file")
	fl.BoolVar(&f.noKey, "no-key", false, "don't create a first pg_ key")
	fl.BoolVarP(&f.yes, "yes", "y", false, "don't ask; use flags and detected defaults")
	fl.StringVar(&f.protection, "protection", string(config.ProtectRecommended), "guardrails: recommended, strict, log (dry run) or off")
	fl.IntVar(&f.budget, "budget", defaultBudget, "daily USD budget per pg_ key; 0 = none")
	fl.StringSliceVar(&f.connect, "connect", nil, "send these agents through PromptGate: "+strings.Join(agentcfg.RouteNames(), ", "))
	fl.BoolVar(&f.service, "service", false, "run PromptGate in the background (promptgate install)")
	return cmd
}

// setupFlags are setup's flags; in a terminal they are the dialog's
// defaults.
type setupFlags struct {
	force, noKey, yes, service bool
	protection                 string
	budget                     int
	connect                    []string
}

// defaultBudget is the daily USD budget setup proposes per pg_ key.
const defaultBudget = 20

func (a *App) setup(f setupFlags) error {
	path := a.configPath
	if path == "" {
		p, err := a.Paths.ConfigFile()
		if err != nil {
			return err
		}
		path = p
	}
	c := setupChoices{provider: a.flags.Provider, listen: a.flags.Listen, keyName: "default", budget: f.budget, service: f.service}
	var err error
	if c.protection, err = config.ParseProtection(f.protection); err != nil {
		return err
	}
	if f.budget < 0 {
		return errors.New("--budget: 0 or more dollars")
	}
	for _, name := range f.connect {
		r, err := routeNamed(name)
		if err != nil {
			return err
		}
		c.agents = append(c.agents, r)
	}
	if c.provider == "" {
		c.provider = a.detectProvider()
	}
	if c.listen == "" {
		c.listen = config.DefaultListen
	}
	if err := validHostPort(c.listen); err != nil {
		return fmt.Errorf("--listen: %w", err)
	}
	if _, ok := a.Catalog.Get(c.provider); !ok {
		return fmt.Errorf("unknown provider %q (available: %s)", c.provider, strings.Join(a.Catalog.Names(), ", "))
	}
	ask := !f.yes && a.interactive()
	var p *prompter
	if ask {
		p = a.prompter()
	}
	a.banner()
	if _, err := os.Stat(path); err == nil && !f.force {
		if !ask {
			return fmt.Errorf("%s already exists (use --force to overwrite)", path)
		}
		if ok, err := p.confirm(path+" exists. Overwrite it?", false); err != nil || !ok {
			fmt.Fprintln(a.Out, "Kept the existing config.")
			return ignoreAbort(err)
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if ask {
		c.agents = nil // asked one by one
		if err := a.wizard(p, &c); err != nil {
			fmt.Fprintln(a.Out, "\nSetup cancelled — nothing was written.")
			return ignoreAbort(err)
		}
		fmt.Fprintln(a.Out)
	} else {
		c.key = a.hasServerKey(c.provider)
	}
	c.key = c.key && !f.noKey
	if !c.key {
		c.budget = 0
	}
	body, err := a.renderConfig(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return err
	}
	return a.finishSetup(path, c)
}

// ignoreAbort turns Ctrl-D into a clean exit.
func ignoreAbort(err error) error {
	if errors.Is(err, errAborted) {
		return nil
	}
	return err
}

// providerEntry is one providers: item of the written config.
type providerEntry struct{ Name, Key, Note string }

// renderConfig fills the config template. Keys reference environment
// variables; a key typed into setup is written as a quoted literal.
func (a *App) renderConfig(c setupChoices) ([]byte, error) {
	entries := []providerEntry{{"openai", "${OPENAI_API_KEY}", ""}, {"anthropic", "${ANTHROPIC_API_KEY}", ""}}
	if c.apiKey != "" {
		lit := providerEntry{c.provider, yamlSecret(c.apiKey), "entered in setup — keep this file private"}
		replaced := false
		for i := range entries {
			if entries[i].Name == c.provider {
				entries[i], replaced = lit, true
			}
		}
		if !replaced {
			entries = append(entries, lit)
		}
	}
	guardrails := config.GuardrailsYAML(c.protection)
	if c.guards != nil {
		guardrails = config.GuardrailsYAMLFor(c.guards)
	}
	var buf bytes.Buffer
	err := tmpl.Execute(&buf, map[string]any{
		"Listen": c.listen, "Provider": c.provider, "Presets": strings.Join(a.Catalog.Names(), ", "), "Providers": entries,
		"Guardrails": guardrails, "Budget": c.budget, "UI": c.ui,
	})
	return buf.Bytes(), err
}

// yamlSecret quotes s for YAML; $ is doubled so it isn't expanded.
func yamlSecret(s string) string {
	b, _ := json.Marshal(strings.ReplaceAll(s, "$", "$$"))
	return string(b)
}

// detectProvider prefers openai, then any preset whose key is set.
func (a *App) detectProvider() string {
	if p, ok := a.Catalog.Get(config.DefaultProvider); ok && a.Getenv(p.APIKeyEnv) != "" {
		return p.Name
	}
	for _, name := range a.Catalog.Names() {
		if p, _ := a.Catalog.Get(name); p.APIKeyEnv != "" && a.Getenv(p.APIKeyEnv) != "" {
			return name
		}
	}
	return config.DefaultProvider
}

// hasServerKey reports whether the provider's key variable is set.
func (a *App) hasServerKey(provider string) bool {
	p, ok := a.Catalog.Get(provider)
	return ok && p.APIKeyEnv != "" && a.Getenv(p.APIKeyEnv) != ""
}

// createFirstKey adds a first pg_ key unless the keys file already
// holds keys (re-running setup must never multiply keys).
func (a *App) createFirstKey(keysPath, name string) error {
	keys, err := config.LoadKeysFile(keysPath)
	if err != nil || len(keys) > 0 {
		return err
	}
	plain, hash, err := auth.Generate()
	if err != nil {
		return err
	}
	if err := config.SaveKeysFile(keysPath, []config.Key{{Name: name, Hash: hash}}); err != nil {
		return err
	}
	fmt.Fprintln(a.Out)
	return a.printNewKey(name, plain)
}
