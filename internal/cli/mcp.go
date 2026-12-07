// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
	mcpgateway "github.com/promptgate-ai/promptgate/internal/mcp/gateway"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/proxy"
)

func newMCPCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Inspect the MCP servers behind the gateway",
		Long: "The MCP gateway puts the servers under mcp.servers behind one MCP\n" +
			"endpoint. These commands connect to them directly — local programs\n" +
			"are started and stopped again — so they work without a running gateway.",
	}
	cmd.AddCommand(newMCPServersCommand(app), newMCPToolsCommand(app), newMCPCallCommand(app),
		newMCPImportCommand(app), newMCPSetupCommand(app), newMCPConnectCommand(app),
		newMCPPinsCommand(app), newMCPAcceptCommand(app), newMCPUnpinCommand(app))
	return cmd
}

// probe is what connecting to one server found.
type probe struct {
	srv   servers.Server
	era   string
	ver   string
	tools []servers.Tool
	err   error
}

// probeServers connects to the named servers (all when names is empty)
// in parallel and lists their tools.
func (a *App) probeServers(ctx context.Context, full *config.Config, names []string, timeout time.Duration) ([]probe, error) {
	cfg := full.MCP
	if len(names) > 0 {
		keep := map[string]config.MCPServer{}
		for _, n := range names {
			sc, ok := cfg.Servers[n]
			if !ok {
				return nil, fmt.Errorf("no MCP server %q in mcp.servers", n)
			}
			keep[n] = sc
		}
		cfg.Servers = keep
	}
	set := servers.New(proxy.NewPool(), nil)
	defer set.Close()
	extras, closeExtras := a.cliExtras(full)
	defer closeExtras()
	set.SetExtras(extras)
	set.Apply(cfg)
	all := set.All()
	out := make([]probe, len(all))
	var wg sync.WaitGroup
	for i, srv := range all {
		wg.Go(func() {
			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			p := probe{srv: srv}
			info, err := srv.Conn.Info(cctx)
			if err == nil {
				p.era, p.ver = info.Era.String(), info.Version
				p.tools, err = servers.ListTools(cctx, srv)
			}
			p.err = err
			out[i] = p
		})
	}
	wg.Wait()
	return out, nil
}

func newMCPServersCommand(app *App) *cobra.Command {
	var asJSON bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "servers",
		Short: "Connect to every MCP server and show its protocol and tool count",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			if len(l.cfg.MCP.Servers) == 0 {
				_, err := fmt.Fprintln(app.Out, "No MCP servers configured — add them under mcp.servers (see docs/mcp.md).")
				return err
			}
			ps, err := app.probeServers(cmd.Context(), l.cfg, nil, timeout)
			if err != nil {
				return err
			}
			disabled := disabledServers(l.cfg.MCP)
			failed := 0
			for _, p := range ps {
				if p.err != nil {
					failed++
				}
			}
			if asJSON {
				err = printServersJSON(app, ps, disabled)
			} else {
				err = printServers(app, ps, disabled)
			}
			if err == nil && failed > 0 {
				err = fmt.Errorf("%d of %d MCP servers failed", failed, len(ps))
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	cmd.Flags().DurationVar(&timeout, "timeout", time.Minute, "how long each server may take")
	return cmd
}

func disabledServers(cfg config.MCP) []string {
	var out []string
	for name, s := range cfg.Servers {
		if s.Disabled {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func printServers(app *App, ps []probe, disabled []string) error {
	w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTRANSPORT\tTARGET\tSTATUS\tPROTOCOL\tTOOLS")
	for _, p := range ps {
		status, proto, tools := "ok", p.ver+" ("+p.era+")", fmt.Sprint(len(p.tools))
		if p.err != nil {
			status, proto, tools = "error: "+oneLine(p.err.Error()), "-", "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", p.srv.Name, p.srv.Transport(), clipText(p.srv.Target(), 50), status, proto, tools)
	}
	for _, name := range disabled {
		fmt.Fprintf(w, "%s\t-\t-\tdisabled\t-\t-\n", name)
	}
	return w.Flush()
}

func printServersJSON(app *App, ps []probe, disabled []string) error {
	type row struct {
		Name      string `json:"name"`
		Transport string `json:"transport,omitempty"`
		Target    string `json:"target,omitempty"`
		Status    string `json:"status"`
		Error     string `json:"error,omitempty"`
		Era       string `json:"era,omitempty"`
		Version   string `json:"version,omitempty"`
		Tools     int    `json:"tools"`
	}
	out := []row{}
	for _, p := range ps {
		r := row{Name: p.srv.Name, Transport: p.srv.Transport(), Target: p.srv.Target(), Status: "ok",
			Era: p.era, Version: p.ver, Tools: len(p.tools)}
		if p.err != nil {
			r.Status, r.Error = "error", p.err.Error()
		}
		out = append(out, r)
	}
	for _, name := range disabled {
		out = append(out, row{Name: name, Status: "disabled"})
	}
	return json.NewEncoder(app.Out).Encode(out)
}

func newMCPToolsCommand(app *App) *cobra.Command {
	var asJSON bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "tools [server]",
		Short: "List the tools agents see, named <server>__<tool>",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			var ps []probe
			if len(args) == 0 || args[0] != config.MCPEndpoints {
				if ps, err = app.probeServers(cmd.Context(), l.cfg, args, timeout); err != nil {
					return err
				}
			}
			if len(args) == 0 || args[0] == config.MCPEndpoints {
				if ep, err := endpointProbe(l.cfg); err != nil {
					return err
				} else if len(ep.tools) > 0 || len(args) > 0 {
					ps = append(ps, ep)
				}
			}
			sep := l.cfg.MCP.Separator
			if asJSON {
				return printToolsJSON(app, ps, sep)
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "TOOL\tDESCRIPTION")
			var errs []error
			for _, p := range ps {
				if p.err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", p.srv.Name, p.err))
					continue
				}
				for _, t := range p.tools {
					fmt.Fprintf(w, "%s\t%s\n", servers.Qualified(p.srv.Name, t.Name, sep), clipText(oneLine(t.Description), 80))
				}
			}
			if err := w.Flush(); err != nil {
				return err
			}
			return errors.Join(errs...)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the tool definitions as JSON")
	cmd.Flags().DurationVar(&timeout, "timeout", time.Minute, "how long each server may take")
	return cmd
}

func printToolsJSON(app *App, ps []probe, sep string) error {
	type row struct {
		Name       string          `json:"name"`
		Server     string          `json:"server"`
		Tool       string          `json:"tool"`
		Definition json.RawMessage `json:"definition"`
	}
	out := []row{}
	var errs []error
	for _, p := range ps {
		if p.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.srv.Name, p.err))
		}
		for _, t := range p.tools {
			out = append(out, row{servers.Qualified(p.srv.Name, t.Name, sep), p.srv.Name, t.Name, json.RawMessage(t.Raw)})
		}
	}
	if err := json.NewEncoder(app.Out).Encode(out); err != nil {
		return err
	}
	return errors.Join(errs...)
}

// endpointProbe lists the AI Gateway endpoints served as tools, like a
// server named "endpoint".
func endpointProbe(cfg *config.Config) (probe, error) {
	p := probe{srv: servers.Server{Name: config.MCPEndpoints}}
	if !cfg.MCP.EndpointTools() {
		return p, nil
	}
	loc, _ := cfg.Budgets.Location() // validated on load
	set, err := endpoint.CompileAll(cfg.Endpoints, loc)
	if err != nil {
		return p, err
	}
	for _, ep := range set.All() {
		if ep.Config.AsTool() {
			p.tools = append(p.tools, servers.Tool{Name: ep.Slug, Description: ep.Config.Description,
				Raw: mcpgateway.EndpointTool(ep, cfg.MCP.Separator)})
		}
	}
	return p, nil
}

func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
