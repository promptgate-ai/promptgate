// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/mcp/agentcfg"
)

// backupSuffix names the copy of an agent's config taken before
// PromptGate first changes it.
const backupSuffix = ".before-promptgate"

func newConnectCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "connect <" + strings.Join(agentcfg.RouteNames(), "|") + ">",
		Short: "Send a coding agent's model requests through PromptGate",
		Long: "connect sets the agent's base URL to this gateway in its own config file\n" +
			"(Claude Code: ~/.claude/settings.json, Codex: ~/.codex/config.toml), so the\n" +
			"agent needs no environment variable. The file is copied to <file>" + backupSuffix + "\n" +
			"before the first change. Keep the gateway running (promptgate install), or\n" +
			"the agent can't reach its model; promptgate disconnect undoes it.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: agentcfg.RouteNames(),
		RunE: func(_ *cobra.Command, args []string) error {
			r, err := routeNamed(args[0])
			if err != nil {
				return err
			}
			url, err := app.modelURL()
			if err != nil {
				return err
			}
			path, err := app.connect(r, url)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(app.Out, "%s now sends its requests to %s (%s). Restart running sessions.\n", r.Name, url, path)
			return err
		},
	}
}

func newDisconnectCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:       "disconnect <" + strings.Join(agentcfg.RouteNames(), "|") + ">",
		Short:     "Send a coding agent's model requests directly to its provider again",
		Long:      "disconnect removes the base URL connect set. A base URL pointing elsewhere is left alone.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: agentcfg.RouteNames(),
		RunE: func(_ *cobra.Command, args []string) error {
			r, err := routeNamed(args[0])
			if err != nil {
				return err
			}
			url, err := app.modelURL()
			if err != nil {
				return err
			}
			changed, err := app.disconnect(r, url)
			switch {
			case err != nil:
				return err
			case !changed:
				_, err = fmt.Fprintf(app.Out, "%s doesn't send its requests to %s.\n", r.Name, url)
			default:
				_, err = fmt.Fprintf(app.Out, "%s sends its requests directly again. Restart running sessions.\n", r.Name)
			}
			return err
		},
	}
}

func routeNamed(name string) (agentcfg.Route, error) {
	for _, r := range agentcfg.Routes {
		if r.Slug() == name {
			return r, nil
		}
	}
	return agentcfg.Route{}, fmt.Errorf("unknown agent %q (use %s)", name, strings.Join(agentcfg.RouteNames(), ", "))
}

// modelURL is where agents reach this gateway, from the config.
func (a *App) modelURL() (string, error) {
	l, err := a.load()
	if err != nil {
		return "", err
	}
	return agentcfg.ModelURL(l.cfg), nil
}

// connect points the agent at url, backing its file up first.
func (a *App) connect(r agentcfg.Route, url string) (string, error) {
	path := r.Path(a.agentEnv())
	cur, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return path, err
	}
	out, err := r.Set(cur, url)
	if err != nil {
		return path, fmt.Errorf("%s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return path, err
	}
	if cur != nil {
		if _, err := os.Stat(path + backupSuffix); errors.Is(err, fs.ErrNotExist) {
			if err := os.WriteFile(path+backupSuffix, cur, 0o600); err != nil {
				return path, err
			}
		}
	}
	return path, configedit.WriteAtomic(path, out, 0o600)
}

// disconnect removes the routing to url, if the agent has it.
func (a *App) disconnect(r agentcfg.Route, url string) (bool, error) {
	path := r.Path(a.agentEnv())
	cur, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	out, changed, err := r.Unset(cur, url)
	if err != nil || !changed {
		return false, err
	}
	return true, configedit.WriteAtomic(path, out, 0o600)
}

// connected lists the agents whose config points at url.
func (a *App) connected(url string) []agentcfg.Route {
	var out []agentcfg.Route
	for _, r := range agentcfg.Routes {
		cur, err := os.ReadFile(r.Path(a.agentEnv()))
		if err != nil {
			continue
		}
		if _, changed, err := r.Unset(cur, url); err == nil && changed {
			out = append(out, r)
		}
	}
	return out
}

func (a *App) lookPath(name string) (string, error) {
	if a.LookPath != nil {
		return a.LookPath(name)
	}
	return exec.LookPath(name)
}

// offerDisconnect points out agents still routed to this gateway once
// its service is gone, and in a terminal offers to route them back.
func (a *App) offerDisconnect() error {
	url, err := a.modelURL()
	if err != nil {
		return nil // no readable config: nothing to compare with
	}
	for _, r := range a.connected(url) {
		fmt.Fprintf(a.Out, "%s still sends its requests to %s, which nothing serves now.\n", r.Name, url)
		if !a.interactive() {
			fmt.Fprintf(a.Out, "  Undo: promptgate disconnect %s\n", r.Slug())
			continue
		}
		yes, err := a.prompter().confirm("Send them directly to the provider again?", true)
		if err != nil || !yes {
			return ignoreAbort(err)
		}
		if _, err := a.disconnect(r, url); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "%s sends its requests directly again.\n", r.Name)
	}
	return nil
}
