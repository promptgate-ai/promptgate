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
	"github.com/promptgate-ai/promptgate/internal/snapshot"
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
			if _, err := snapshot.Build(l.cfg, app.Catalog, app.Getenv); err != nil {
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
	var force, noKey, yes bool
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Write a config file and show how to connect clients",
		Long: "setup writes a commented promptgate.yaml to the OS config directory\n" +
			"(or --config). In a terminal it asks for the provider, its API key, the\n" +
			"listen address and a first pg_ key. With --yes, or without a terminal,\n" +
			"it asks nothing: the provider is --provider, otherwise the first one\n" +
			"whose API key is in the environment, otherwise openai; a first pg_ key\n" +
			"named \"default\" is created when that key is found.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return app.setup(force, noKey, yes)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config file")
	cmd.Flags().BoolVar(&noKey, "no-key", false, "don't create a first pg_ key")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask; use flags and detected defaults")
	return cmd
}

func (a *App) setup(force, noKey, yes bool) error {
	path := a.configPath
	if path == "" {
		p, err := a.Paths.ConfigFile()
		if err != nil {
			return err
		}
		path = p
	}
	c := setupChoices{provider: a.flags.Provider, listen: a.flags.Listen, keyName: "default"}
	if c.provider == "" {
		c.provider = a.detectProvider()
	}
	if c.listen == "" {
		c.listen = config.DefaultListen
	}
	if _, ok := a.Catalog.Get(c.provider); !ok {
		return fmt.Errorf("unknown provider %q (available: %s)", c.provider, strings.Join(a.Catalog.Names(), ", "))
	}
	ask := !yes && a.interactive()
	var p *prompter
	if ask {
		p = a.prompter()
	}
	a.banner()
	if _, err := os.Stat(path); err == nil && !force {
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
		if err := a.wizard(p, &c); err != nil {
			fmt.Fprintln(a.Out, "\nSetup cancelled — nothing was written.")
			return ignoreAbort(err)
		}
		fmt.Fprintln(a.Out)
	} else {
		c.key = a.hasServerKey(c.provider)
	}
	c.key = c.key && !noKey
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
	if err := a.printNextSteps(path, c); err != nil {
		return err
	}
	if !c.key {
		return nil
	}
	return a.createFirstKey(config.Default().KeysPath(path), c.keyName)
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
	var buf bytes.Buffer
	err := tmpl.Execute(&buf, map[string]any{
		"Listen": c.listen, "Provider": c.provider, "Presets": strings.Join(a.Catalog.Names(), ", "), "Providers": entries,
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

func (a *App) printNextSteps(path string, c setupChoices) error {
	_, err := fmt.Fprintf(a.Out, `Wrote %s (default provider: %s)

Next steps:
  promptgate start
  export OPENAI_BASE_URL=http://%s/v1        # OpenAI SDKs, Codex
  export ANTHROPIC_BASE_URL=http://%s        # Anthropic SDKs, Claude Code
`, path, c.provider, c.listen, c.listen)
	return err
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
