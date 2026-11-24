// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/mcp/agentcfg"
)

// agentEnv is where the agents' config files are for this process.
func (a *App) agentEnv() agentcfg.Env {
	home, _ := a.Paths.Home()
	cwd, _ := os.Getwd()
	return agentcfg.Env{Home: home, Cwd: cwd, GOOS: a.Paths.GOOS, AppData: a.Getenv("APPDATA"),
		ClaudeDir: a.Getenv("CLAUDE_CONFIG_DIR"), CodexDir: a.Getenv("CODEX_HOME")}
}

func newMCPImportCommand(app *App) *cobra.Command {
	var write, force bool
	cmd := &cobra.Command{
		Use:   "import [file…]",
		Short: "Take over the MCP servers configured in Claude Code, Claude Desktop, Cursor or VS Code",
		Long: "import reads the agents' MCP configs — the files named, or .mcp.json, .cursor/mcp.json and\n" +
			".vscode/mcp.json here plus ~/.claude.json, ~/.cursor/mcp.json and Claude Desktop's config —\n" +
			"and shows the mcp.servers entries they become. Secrets (tokens, keys, passwords) are\n" +
			"replaced by ${ENV} references, with the variables to set listed. --write adds the entries to\n" +
			"the config, checked like every change; the running gateway picks them up.",
		RunE: func(_ *cobra.Command, files []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			found, err := app.importServers(l.cfg, files, force)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				_, err := fmt.Fprintln(app.Out, "No MCP servers found — name an agent config file to read.")
				return err
			}
			if err := printImported(app, found); err != nil || !write {
				return err
			}
			return app.writeImported(l, found)
		},
	}
	cmd.Flags().BoolVar(&write, "write", false, "add the servers to the config file")
	cmd.Flags().BoolVar(&force, "force", false, "replace servers of the same name already in mcp.servers")
	return cmd
}

// importServers reads the files (or the agents' usual ones) and marks
// what can't or won't be imported.
func (a *App) importServers(cfg *config.Config, files []string, force bool) ([]agentcfg.Imported, error) {
	explicit := len(files) > 0
	if !explicit {
		for _, loc := range agentcfg.Locations(a.agentEnv()) {
			files = append(files, loc.Path)
		}
	}
	self := selfCheck(cfg)
	var out []agentcfg.Imported
	taken := map[string]bool{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if errors.Is(err, fs.ErrNotExist) && !explicit {
			continue
		}
		if err != nil {
			return nil, err
		}
		ims, err := agentcfg.Parse(raw, f, self)
		if err != nil {
			return nil, err
		}
		for _, im := range ims {
			switch {
			case im.Skip != "":
			case taken[im.Name]:
				im.Skip = "already imported from an earlier file"
			case cfg.MCP.Servers[im.Name].URL != "" || cfg.MCP.Servers[im.Name].Command != "":
				if !force {
					im.Skip = "mcp.servers has a server of that name (--force replaces it)"
				}
			}
			if im.Skip == "" {
				taken[im.Name] = true
			}
			out = append(out, im)
		}
	}
	return out, nil
}

// selfCheck recognises PromptGate in an agent's config: its own MCP
// endpoint, or the connect shim.
func selfCheck(cfg *config.Config) func(agentcfg.Entry) bool {
	own, _ := url.Parse(agentcfg.GatewayURL(cfg))
	port := own.Port()
	return func(e agentcfg.Entry) bool {
		if e.Command != "" {
			base := strings.TrimSuffix(filepath.Base(e.Command), ".exe")
			return base == "promptgate" && slices.Contains(e.Args, "connect")
		}
		u, err := url.Parse(e.URL)
		if err != nil || u.Port() != port || strings.TrimSuffix(u.Path, "/") != strings.TrimSuffix(own.Path, "/") {
			return false
		}
		h := u.Hostname()
		return h == own.Hostname() || h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
}

func printImported(app *App, found []agentcfg.Imported) error {
	w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tFROM\tFILE\tRESULT")
	servers := map[string]config.MCPServer{}
	vars := map[string]bool{}
	for _, im := range found {
		result := "imported"
		if im.Skip != "" {
			result = "skipped: " + im.Skip
		} else {
			servers[im.Name] = im.Server
			for _, v := range im.Env {
				vars[v] = true
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", im.Name, im.From, im.Source, result)
		for _, n := range im.Notes {
			fmt.Fprintf(w, "\t\t\t  note: %s\n", n)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if len(servers) == 0 {
		return nil
	}
	b, err := yaml.Marshal(map[string]any{"mcp": map[string]any{"servers": servers}})
	if err != nil {
		return err
	}
	fmt.Fprintf(app.Out, "\n%s", b)
	if len(vars) > 0 {
		names := make([]string, 0, len(vars))
		for v := range vars {
			names = append(names, v)
		}
		sort.Strings(names)
		fmt.Fprintf(app.Out, "\nSecrets became ${ENV} references. Set these in PromptGate's environment:\n  %s\n", strings.Join(names, " "))
		fmt.Fprintln(app.Out, "(for the background service: promptgate install --pass-env NAME)")
	}
	return nil
}

func (a *App) writeImported(l *loaded, found []agentcfg.Imported) error {
	cur, err := configedit.Read(l.path)
	if err != nil {
		return err
	}
	d, err := configedit.Parse(cur.Raw)
	if err != nil {
		return err
	}
	var names []string
	for _, im := range found {
		if im.Skip != "" {
			continue
		}
		node, err := configedit.Node(im.Server)
		if err != nil {
			return err
		}
		if err := d.SetNode(node, "mcp", "servers", im.Name); err != nil {
			return err
		}
		names = append(names, im.Name)
	}
	if len(names) == 0 {
		return nil
	}
	raw, err := d.Bytes()
	if err != nil {
		return err
	}
	w := &configedit.Writer{Check: func(path string, raw []byte) error {
		_, _, err := config.Load(config.Options{Path: l.path, Getenv: a.Getenv, Flags: a.flags, Files: config.Overlay{filepath.Clean(path): raw}})
		return err
	}}
	if _, err := w.Save(l.path, cur.Hash, raw); err != nil {
		return err
	}
	a.recordCLI(context.Background(), l.cfg, "mcp_server.imported", strings.Join(names, ", ")+" into "+filepath.Base(l.path))
	_, err = fmt.Fprintf(a.Out, "\nAdded %d server(s) to %s; a running gateway picks them up.\n", len(names), l.path)
	return err
}
