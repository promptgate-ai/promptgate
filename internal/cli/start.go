// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/console"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/surface/agentproxy"
	"github.com/promptgate-ai/promptgate/internal/version"
)

func newStartCommand(app *App) *cobra.Command {
	var quiet bool
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Run the gateway in the foreground",
		Long: "start serves the OpenAI and Anthropic API paths on the listen address.\n" +
			"Ctrl-C stops it gracefully; SIGHUP reloads the config (Linux, macOS).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if quiet {
				app.flags.Console = string(config.ConsoleOff)
			}
			// Under launchd / systemd / the Windows SCM, run through the
			// service runtime so stop requests shut down gracefully.
			if handled, err := app.runAsService(app.serve); handled {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return app.serve(ctx)
		},
	}
	cmd.Flags().BoolVarP(&quiet, "quiet", "q", false, "don't print a line per request (same as logging.console: off)")
	return cmd
}

// serve runs the gateway until ctx is cancelled.
func (a *App) serve(ctx context.Context) error {
	l, err := a.load()
	if err != nil {
		return err
	}
	snap, err := snapshot.Build(l.cfg, a.Catalog, a.Getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(a.Err, &slog.HandlerOptions{Level: slog.LevelInfo}))
	var srv *server.Server
	out, err := a.openSinks(l.cfg, func() *snapshot.Snapshot { return srv.Current() }, log)
	if err != nil {
		return err
	}
	defer out.close() // runs after Serve has drained in-flight requests
	srv = server.New(snap, log, out.observe, agentproxy.WithBudgets(out.budgets))

	ln, err := net.Listen("tcp", l.cfg.Server.Listen)
	if err != nil {
		return err
	}
	a.printBanner(ln.Addr().String(), snap, out)
	if host, _, _ := net.SplitHostPort(l.cfg.Server.Listen); !isLoopback(host) {
		log.Warn("listening beyond localhost — make sure only trusted clients can reach this port", "listen", l.cfg.Server.Listen)
	}
	trigger := make(chan struct{}, 1)
	go a.watchReload(ctx, srv, log, trigger)
	go watchFiles(ctx, []string{l.path, l.src.KeysPath}, watchInterval, trigger)
	if sigs := reloadSignals(); len(sigs) > 0 {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, sigs...)
		defer signal.Stop(ch)
		go forwardSignals(ctx, ch, trigger)
	}
	return srv.Serve(ctx, ln)
}

func (a *App) rebuild() (*snapshot.Snapshot, error) {
	l, err := a.load()
	if err != nil {
		return nil, err
	}
	return snapshot.Build(l.cfg, a.Catalog, a.Getenv)
}

// consoleMode decides whether request lines are printed, and in colour.
// auto prints only when stdout is a terminal; NO_COLOR disables colour.
func (a *App) consoleMode(mode config.ConsoleMode) (live, color bool) {
	f, isFile := a.Out.(*os.File)
	tty := isFile && console.IsTerminal(f)
	switch mode {
	case config.ConsoleOn:
		live = true
	case config.ConsoleAuto:
		live = tty
	}
	return live, live && tty && a.Getenv("NO_COLOR") == ""
}

func (a *App) printBanner(addr string, snap *snapshot.Snapshot, out *sinks) {
	scope := ""
	if host, port, err := net.SplitHostPort(addr); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
			addr, scope = net.JoinHostPort("127.0.0.1", port), " (all interfaces)"
		}
	}
	fmt.Fprintf(a.Out, "PromptGate %s listening on http://%s%s\n", version.Version, addr, scope)
	fmt.Fprintf(a.Out, "  default provider  %s\n", snap.Providers.Default.Name)
	fmt.Fprintf(a.Out, "  auth mode         %s (%d pg_ keys)\n", snap.Config.Auth.Mode, snap.Keys.Len())
	fmt.Fprintf(a.Out, "  OpenAI SDKs       OPENAI_BASE_URL=http://%s/v1\n", addr)
	fmt.Fprintf(a.Out, "  Anthropic SDKs    ANTHROPIC_BASE_URL=http://%s\n", addr)
	if out.logPath != "" {
		fmt.Fprintf(a.Out, "  request log       %s\n", out.logPath)
	}
	if out.live {
		fmt.Fprintln(a.Out, "\nRequests (--quiet to hide):")
	}
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
