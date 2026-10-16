// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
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
	var force bool
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Write a default config file and show how to connect clients",
		Long: "setup writes a commented promptgate.yaml to the OS config directory\n" +
			"(or --config). The default provider is --provider, otherwise the first\n" +
			"provider whose API key is found in the environment, otherwise openai.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			path := app.configPath
			if path == "" {
				p, err := app.Paths.ConfigFile()
				if err != nil {
					return err
				}
				path = p
			}
			if _, err := os.Stat(path); err == nil && !force {
				return fmt.Errorf("%s already exists (use --force to overwrite)", path)
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			body, provider, err := app.renderConfig()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, body, 0o600); err != nil {
				return err
			}
			return app.printNextSteps(path, provider)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config file")
	return cmd
}

// renderConfig fills the config template for the chosen listen address and provider.
func (a *App) renderConfig() ([]byte, string, error) {
	listen := a.flags.Listen
	if listen == "" {
		listen = config.DefaultListen
	}
	provider := a.flags.Provider
	if provider == "" {
		provider = a.detectProvider()
	}
	if _, ok := a.Catalog.Get(provider); !ok {
		return nil, "", fmt.Errorf("unknown provider %q (available: %s)", provider, strings.Join(a.Catalog.Names(), ", "))
	}
	var buf bytes.Buffer
	err := tmpl.Execute(&buf, map[string]string{
		"Listen": listen, "Provider": provider, "Presets": strings.Join(a.Catalog.Names(), ", "),
	})
	return buf.Bytes(), provider, err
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

func (a *App) printNextSteps(path, provider string) error {
	listen := a.flags.Listen
	if listen == "" {
		listen = config.DefaultListen
	}
	_, err := fmt.Fprintf(a.Out, `Wrote %s (default provider: %s)

Next steps:
  promptgate start
  export OPENAI_BASE_URL=http://%s/v1        # OpenAI SDKs, Codex
  export ANTHROPIC_BASE_URL=http://%s        # Anthropic SDKs, Claude Code
`, path, provider, listen, listen)
	return err
}
