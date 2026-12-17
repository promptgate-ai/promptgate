// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/configschema"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// configGeneratorURL builds a config in the browser, from the same
// schema `promptgate config schema` prints.
const configGeneratorURL = "https://config.promptgate.dev"

func newConfigCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read and change single settings of the config file",
		Long: "Settings are named by their path, the keys joined with dots:\n" +
			"  promptgate config get limits.models.smart\n" +
			"  promptgate config set limits.models.smart 60/m\n" +
			"  promptgate config set budgets.keys.ci '{daily_usd: 5}'\n" +
			"  promptgate config unset limits.models.smart\n" +
			"A dot inside a key is written \\. (prices.openai.gpt-4\\.1). Values are YAML.\n" +
			"A change is checked like promptgate validate before it is written, the\n" +
			"previous file is kept as a backup, and a running gateway applies it.",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use: "get <path>", Short: "Print a setting as the config file has it", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return app.configGet(args[0]) },
		},
		&cobra.Command{
			Use: "set <path> <value>", Short: "Set a setting; the value is YAML", Args: cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error { return app.configSet(args[0], &args[1]) },
		},
		&cobra.Command{
			Use: "unset <path>", Short: "Remove a setting, so its default applies", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return app.configSet(args[0], nil) },
		},
		&cobra.Command{
			Use: "schema", Short: "Print the JSON Schema of the config file, for editors", Args: cobra.NoArgs,
			Long: "The config file's JSON Schema (draft 2020-12), built from this binary: every key,\n" +
				"its type and what it does, each guardrail with its own settings. Editors with\n" +
				"yaml-language-server check and complete the file with it - put this line on top:\n" +
				"  # yaml-language-server: $schema=" + configschema.ID,
			RunE: func(*cobra.Command, []string) error {
				out, err := configschema.Generate(version.Version)
				if err == nil {
					_, err = app.Out.Write(out)
				}
				return err
			},
		},
		&cobra.Command{
			Use: "path", Short: "Print where the config file is", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				path, err := app.configFile()
				if err == nil {
					_, err = fmt.Fprintln(app.Out, path)
				}
				return err
			},
		},
	)
	return cmd
}

// configFile is the file config edits: --config, $PROMPTGATE_CONFIG or
// the OS default.
func (a *App) configFile() (string, error) {
	if a.configPath != "" {
		return filepath.Clean(a.configPath), nil
	}
	p, err := a.Paths.ConfigFile()
	return filepath.Clean(p), err // the OS's own separators, also on Windows
}

// splitPath turns "a.b\.c" into ["a", "b.c"].
func splitPath(s string) ([]string, error) {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '.':
			cur.WriteByte('.')
			i++
		case s[i] == '.':
			parts, cur = append(parts, cur.String()), strings.Builder{}
		default:
			cur.WriteByte(s[i])
		}
	}
	parts = append(parts, cur.String())
	for _, p := range parts {
		if p == "" {
			return nil, fmt.Errorf("%q: empty key in the path", s)
		}
	}
	return parts, nil
}

func (a *App) configGet(name string) error {
	path, err := splitPath(name)
	if err != nil {
		return err
	}
	file, err := a.configFile()
	if err != nil {
		return err
	}
	f, err := configedit.Read(file)
	if err != nil {
		return err
	}
	d, err := configedit.Parse(f.Raw)
	if err != nil {
		return err
	}
	n := d.Get(path...)
	if n == nil {
		return fmt.Errorf("%s is not set in %s — the default applies (promptgate info shows the effective values)", name, file)
	}
	if n.Kind == yaml.ScalarNode {
		_, err = fmt.Fprintln(a.Out, n.Value)
		return err
	}
	out, err := yaml.Marshal(n)
	if err == nil {
		_, err = a.Out.Write(out)
	}
	return err
}

// configSet sets name to value (YAML), or removes it when value is nil.
func (a *App) configSet(name string, value *string) error {
	path, err := splitPath(name)
	if err != nil {
		return err
	}
	file, err := a.configFile()
	if err != nil {
		return err
	}
	f, err := configedit.Read(file)
	if err != nil {
		return err
	}
	if f.Hash == "" {
		return fmt.Errorf("%s doesn't exist yet — promptgate start or promptgate setup writes it", file)
	}
	d, err := configedit.Parse(f.Raw)
	if err != nil {
		return err
	}
	verb := "unset"
	if value == nil {
		if !d.Delete(path...) {
			return fmt.Errorf("%s is not set in %s", name, file)
		}
	} else {
		var n yaml.Node
		if err := yaml.Unmarshal([]byte(*value), &n); err != nil {
			return fmt.Errorf("value: %w", err)
		}
		if len(n.Content) == 0 { // an empty value
			n = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str"}
		} else {
			n = *n.Content[0]
		}
		if err := d.SetNode(&n, path...); err != nil {
			return err
		}
		verb = "set"
	}
	raw, err := d.Bytes()
	if err != nil {
		return err
	}
	w := &configedit.Writer{Check: func(p string, raw []byte) error {
		return a.checkConfig(file, config.Overlay{filepath.Clean(p): raw})
	}}
	res, err := w.Save(file, f.Hash, raw)
	var invalid *configedit.InvalidError
	switch {
	case errors.As(err, &invalid):
		return fmt.Errorf("not changed — %s would make the config invalid: %w", name, invalid.Err)
	case errors.Is(err, configedit.ErrConflict):
		return fmt.Errorf("%s changed while this ran; try again", file)
	case err != nil:
		return err
	case res.Unchanged:
		_, err = fmt.Fprintf(a.Out, "%s already has that value.\n", name)
		return err
	}
	if l, err := a.load(); err == nil {
		// The path, never the value: it may be a secret.
		a.recordCLI(context.Background(), l.cfg, changeAction(path[0]), verb+" "+name)
	}
	_, err = fmt.Fprintf(a.Out, "%s %s in %s (backup: %s). A running gateway applies it within seconds.\n",
		strings.ToUpper(verb[:1])+verb[1:], name, file, res.Backup)
	return err
}

// changeAction names the audit action for a change under a top-level key,
// as the web UI records the same change.
func changeAction(top string) string {
	switch top {
	case "limits":
		return "limit.changed"
	case "budgets":
		return "budget.changed"
	case "guardrails":
		return "guardrail.changed"
	case "providers", "models", "default_provider":
		return "provider.changed"
	case "prices":
		return "pricing.changed"
	}
	return "config.changed"
}
