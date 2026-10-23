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

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/mcp/agentcfg"
	"github.com/promptgate-ai/promptgate/internal/mcp/connect"
)

// defaultKeyEnv holds the agent's pg_ key in its environment.
const defaultKeyEnv = "PROMPTGATE_KEY"

func newMCPSetupCommand(app *App) *cobra.Command {
	var write, global, force bool
	var gatewayURL, keyEnv, createKey string
	cmd := &cobra.Command{
		Use:       "setup <" + strings.Join(agentcfg.Names(), "|") + ">",
		Short:     "Point an agent at the MCP gateway",
		Long:      "setup shows the entry an agent needs to reach the MCP gateway — or writes it with --write.\nThe agent reads its pg_ key from an environment variable (--key-env, default PROMPTGATE_KEY);\n--create-key makes a new key for it and prints it once.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: agentcfg.Names(),
		RunE: func(_ *cobra.Command, args []string) error {
			agent, ok := agentcfg.Agents[args[0]]
			if !ok {
				return fmt.Errorf("unknown agent %q (use %s)", args[0], strings.Join(agentcfg.Names(), ", "))
			}
			l, err := app.load()
			if err != nil {
				return err
			}
			t := agentcfg.Target{URL: gatewayURL, KeyEnv: keyEnv}
			if t.URL == "" {
				t.URL = agentcfg.GatewayURL(l.cfg)
			}
			if t.Binary, err = app.entryBinary(); err != nil {
				return err
			}
			if createKey != "" {
				if t.Key, err = app.createAgentKey(createKey); err != nil {
					return err
				}
			}
			path := agent.Path(app.agentEnv(), global)
			if !write {
				fmt.Fprintf(app.Out, "%s reads %s. Add:\n\n%s\n", agent.Name, path, agent.Entry(t))
				return app.keyHint(t, args[0])
			}
			cur, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			raw, err := agent.Merge(cur, t, force)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := configedit.WriteAtomic(path, raw, 0o600); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "Added %q to %s.\n", agentcfg.EntryName, path)
			return app.keyHint(t, args[0])
		},
	}
	cmd.Flags().BoolVar(&write, "write", false, "write the entry into the agent's config")
	cmd.Flags().BoolVar(&global, "global", false, "the user-wide config instead of the project's (Claude Code, Cursor)")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing promptgate entry")
	cmd.Flags().StringVar(&gatewayURL, "url", "", "the gateway's MCP endpoint (default: from the config)")
	cmd.Flags().StringVar(&keyEnv, "key-env", defaultKeyEnv, "the environment variable the agent reads its pg_ key from")
	cmd.Flags().StringVar(&createKey, "create-key", "", "create a pg_ key of this name for the agent")
	return cmd
}

// entryBinary is the binary an agent config should start: the path it
// was run as, not resolved — a Homebrew link survives upgrades, the
// versioned target doesn't.
func (a *App) entryBinary() (string, error) {
	if a.Executable != nil {
		return a.Executable()
	}
	return os.Executable()
}

// keyHint tells where the agent's key goes.
func (a *App) keyHint(t agentcfg.Target, agent string) error {
	switch {
	case t.Key != "" && agent == "claude-desktop":
		_, err := fmt.Fprintf(a.Out, "\nThe new key is in the entry (shown once — it isn't stored anywhere else):\n  %s\n", t.Key)
		return err
	case t.Key != "":
		_, err := fmt.Fprintf(a.Out, "\nGive the agent its new key (shown once):\n  export %s=%s\n", t.KeyEnv, t.Key)
		return err
	case agent == "claude-desktop":
		_, err := fmt.Fprintln(a.Out, "\nClaude Desktop can't read variables: put a pg_ key into the entry's env (or use --create-key).")
		return err
	}
	_, err := fmt.Fprintf(a.Out, "\nThe agent needs a pg_ key in %s (promptgate keys create <name>, or --create-key).\n", t.KeyEnv)
	return err
}

// createAgentKey adds a key to the keys file and returns it.
func (a *App) createAgentKey(name string) (string, error) {
	kf, err := a.openKeys()
	if err != nil {
		return "", err
	}
	if kf.index(name) >= 0 || slices.Contains(kf.inline, name) {
		return "", fmt.Errorf("a key named %q already exists", name)
	}
	plain, hash, err := auth.Generate()
	if err != nil {
		return "", err
	}
	kf.keys = append(kf.keys, config.Key{Name: name, Hash: hash})
	return plain, a.saveKeys(kf, "key.created", name)
}

func newMCPConnectCommand(app *App) *cobra.Command {
	var gatewayURL, keyEnv string
	cmd := &cobra.Command{
		Use:   "connect",
		Short: "Relay an agent's stdio MCP connection to the running gateway",
		Long: "connect is for agents that only start MCP servers as programs (Claude Desktop): it reads\n" +
			"MCP messages from stdin, sends them to the gateway with the pg_ key in --key-env and writes\n" +
			"the answers to stdout. It needs a running gateway (promptgate start or the service).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			key := app.Getenv(keyEnv)
			if key == "" {
				return fmt.Errorf("no pg_ key in %s", keyEnv)
			}
			if gatewayURL == "" {
				l, err := app.load()
				if err != nil {
					return err
				}
				gatewayURL = agentcfg.GatewayURL(l.cfg)
			}
			in := app.In
			if in == nil {
				in = os.Stdin
			}
			return connect.Run(cmd.Context(), connect.Options{URL: gatewayURL, Key: key, In: in, Out: app.Out})
		},
	}
	cmd.Flags().StringVar(&gatewayURL, "url", "", "the gateway's MCP endpoint (default: from the config)")
	cmd.Flags().StringVar(&keyEnv, "key-env", defaultKeyEnv, "the environment variable holding the pg_ key")
	return cmd
}
