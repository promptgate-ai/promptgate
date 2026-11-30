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
	"github.com/promptgate-ai/promptgate/internal/lists"
	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/pipeline"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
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
			if done, err := app.firstRun(); done || err != nil {
				return err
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
	cmd.Flags().StringVar(&app.flags.Metrics, "metrics", "", "serve Prometheus metrics on host:port (same as metrics.listen)")
	cmd.Flags().StringVar(&app.flags.UI, "ui", "", "serve the web UI on host:port, or off (same as ui.listen / ui.enabled)")
	return cmd
}

// serve runs the gateway until ctx is cancelled.
func (a *App) serve(ctx context.Context) error {
	l, err := a.load()
	if err != nil {
		return err
	}
	watched := &watchSet{base: []string{l.path, l.src.KeysPath, l.src.EndpointsPath}, extra: listFiles(l.cfg)}
	loadedFiles := stamps(watched.paths())
	log := slog.New(slog.NewTextHandler(a.Err, &slog.HandlerOptions{Level: slog.LevelInfo}))
	trigger, hup := make(chan struct{}, 1), make(chan struct{}, 1)
	// A list fetched anew reloads like SIGHUP: no watched file changed.
	fetcher := &lists.Fetcher{Local: a.listStore(), Log: log, OnChange: func() { signalOnce(hup) }}
	if err := fetcher.Prime(ctx, listSources(l.cfg)); err != nil {
		return err
	}
	snap, err := a.buildSnapshot(l.cfg)
	if err != nil {
		return err
	}
	var srv *server.Server
	out, err := a.openSinks(l.path, l.cfg, func() *snapshot.Snapshot { return srv.Current() }, log)
	if err != nil {
		return err
	}
	defer out.close() // runs after Serve has drained in-flight requests
	if out.versions != nil {
		out.versions(snap)
	}
	if out.anomalies != nil {
		// Its own context ends whenever serve returns — also on an early
		// error, when ctx is still live — and before the closers run.
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan struct{})
		go func() { out.anomalies.Run(runCtx); close(done) }()
		// Closers run last-in first: the checks end before the log closes.
		out.closers = append(out.closers, func() { <-done })
	}
	srv = server.New(snap, log, out.observe, pipeline.WithBudgets(out.budgets), pipeline.WithEvents(out.events))
	if out.events != nil {
		fetcher.Publish = out.events.Publish
	}
	fetchCtx, stopFetch := context.WithCancel(ctx)
	defer func() { stopFetch(); fetcher.Wait() }()
	fetcher.Sync(fetchCtx, listSources(l.cfg))
	reloaded := func(next *snapshot.Snapshot) {
		if out.versions != nil {
			out.versions(next)
		}
		fetcher.Sync(fetchCtx, listSources(next.Config))
		watched.setExtra(listFiles(next.Config))
	}
	reloads := make(chan chan error)
	live := func() *config.Config { return srv.Current().Config }
	tokens, closeOAuth, err := a.openOAuth(live, l.path, out.logPath, log, out.events)
	if err != nil {
		return err
	}
	defer closeOAuth() // last: the gateways below use it until they stop
	// Webhooks stop after the audit trail, which publishes its last
	// entries as it stops.
	_, stopWebhooks, err := startWebhooks(ctx, out, live, log)
	if err != nil {
		return err
	}
	defer stopWebhooks()
	trail, stopAudit, err := a.startAudit(ctx, l.path, out, live, log)
	if err != nil {
		return err
	}
	defer stopAudit()
	gw, tools, stopMCP, err := mountMCP(srv, snap, log, mcpMount{observe: out.observe, events: out.events, configPath: l.path, logPath: out.logPath, tokens: tokens, audit: trail,
		check:  func(files config.Overlay) error { return a.checkConfig(l.path, files) },
		reload: func(ctx context.Context) error { return reloadNow(ctx, reloads) }})
	if err != nil {
		return err
	}
	defer stopMCP() // runs after Serve has drained in-flight requests
	defer mountAPIs(srv, snap, log, out.observe, out.events, tokens)()

	ln, err := net.Listen("tcp", l.cfg.Server.Listen)
	if err != nil {
		return err
	}
	// The UI stops whenever serve returns, also when the gateway's own
	// server fails first.
	uiCtx, stopUI := context.WithCancel(ctx)
	web, err := prepareUI(uiCtx, l.cfg, out.logPath, srv, ln.Addr().String(), log, uiEdit{
		Path: l.path, Check: func(files config.Overlay) error { return a.checkConfig(l.path, files) }, Reload: func(ctx context.Context) error { return reloadNow(ctx, reloads) },
		MCP: mcpPanel{gw}, OAuth: tokens, Audit: trail, Sealer: out.sealer, Control: tools, Telemetry: out.otlpCounts,
	})
	if err != nil {
		stopUI()
		_ = ln.Close()
		return err
	}
	defer func() { stopUI(); web.close() }()
	metricsAddr, err := a.startMetrics(ctx, l.cfg.Metrics, srv, out, log)
	if err != nil {
		_ = ln.Close()
		return err
	}
	web.start()
	a.printBanner(ln.Addr().String(), metricsAddr, web, snap, out)
	if host, _, _ := net.SplitHostPort(l.cfg.Server.Listen); !isLoopback(host) {
		log.Warn("listening beyond localhost — make sure only trusted clients can reach this port", "listen", l.cfg.Server.Listen)
	}
	go a.watchReload(ctx, srv, log, trigger, hup, reloads, watched, reloaded)
	go watchFiles(ctx, watched, loadedFiles, watchInterval, trigger)
	if sigs := reloadSignals(); len(sigs) > 0 {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, sigs...)
		defer signal.Stop(ch)
		go forwardSignals(ctx, ch, hup)
	}
	return srv.Serve(ctx, ln)
}

func (a *App) rebuild() (*snapshot.Snapshot, error) {
	l, err := a.load()
	if err != nil {
		return nil, err
	}
	return a.buildSnapshot(l.cfg)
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

// startMetrics serves the metrics endpoint on its own listener and
// returns its address; "" when metrics are off.
func (a *App) startMetrics(ctx context.Context, m config.Metrics, srv *server.Server, out *sinks, log *slog.Logger) (string, error) {
	if out.metrics == nil {
		return "", nil
	}
	srv.Wrap(out.metrics.Track) // requests_in_flight, for OTLP metrics too
	if !m.Enabled() {
		return "", nil // collected for OTLP only: no port
	}
	ln, err := net.Listen("tcp", m.Listen)
	if err != nil {
		return "", fmt.Errorf("metrics.listen: %w", err)
	}
	if host, _, _ := net.SplitHostPort(m.Listen); !isLoopback(host) && m.Token == "" {
		log.Warn("metrics are reachable beyond localhost without a token — set metrics.token", "listen", m.Listen)
	}
	go func() {
		if err := metrics.Serve(ctx, ln, out.metrics.Handler(m.Path, m.Token), log); err != nil {
			log.Error("metrics endpoint stopped", "err", err)
		}
	}()
	return displayAddr(ln.Addr().String()) + m.Path, nil
}

// displayAddr shows a wildcard address as 127.0.0.1, with a scope note.
func displayAddr(addr string) string {
	if host, port, err := net.SplitHostPort(addr); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
			return net.JoinHostPort("127.0.0.1", port)
		}
	}
	return addr
}

func (a *App) printBanner(addr, metricsAddr string, web *webUI, snap *snapshot.Snapshot, out *sinks) {
	scope := ""
	if shown := displayAddr(addr); shown != addr {
		addr, scope = shown, " (all interfaces)"
	}
	a.banner()
	p := &prompter{out: a.Out, color: a.color(), fd: -1}
	row := func(label, value string) { fmt.Fprintf(a.Out, "  %-28s %s\n", label, value) }
	fmt.Fprintf(a.Out, "PromptGate runs on http://%s%s\n\n", addr, scope)
	fmt.Fprintln(a.Out, p.bold("Point your apps here:"))
	row("OpenAI SDKs, Codex", "OPENAI_BASE_URL=http://"+addr+"/v1")
	row("Anthropic SDKs, Claude Code", "ANTHROPIC_BASE_URL=http://"+addr)
	if n := len(snap.Config.MCP.Servers); n > 0 {
		row("MCP agents", fmt.Sprintf("http://%s%s (%d servers)", addr, snap.Config.Surfaces.MCPGateway.Mount, n))
	}
	if n := len(snap.Config.APIs); n > 0 {
		row("API gateway", fmt.Sprintf("http://%s%s/<api>/… (%d APIs)", addr, snap.Config.Surfaces.APIGateway.Mount, n))
	}
	fmt.Fprintln(a.Out, p.dim("  The model name picks the provider: openai:gpt-5, anthropic:claude-…, groq:… — without one, "+
		snap.Providers.Default.Name+"."))

	kv := func(label, value string) { fmt.Fprintf(a.Out, "  %-17s %s\n", label, value) }
	fmt.Fprintln(a.Out)
	kv("guardrails", guardSummary(snap.Config.Guardrails))
	if n := snap.Keys.Len(); n == 0 {
		kv("keys", "none — apps send their own provider key (auth "+string(snap.Config.Auth.Mode)+")")
	} else {
		kv("keys", fmt.Sprintf("%d pg_ keys (auth %s)", n, snap.Config.Auth.Mode))
	}
	switch {
	case web.url != "":
		kv("web UI", web.url)
	case !snap.Config.UI.On():
		kv("web UI", p.dim("off — promptgate start --ui 127.0.0.1:7879, or ui.enabled in the config"))
	}
	if web.password != "" {
		kv("web UI sign-in", "admin / "+web.password)
		fmt.Fprintf(a.Out, "  %-17s first start: shown once (also in %s) — you choose your own password after signing in\n", "", web.pwFile)
	}
	if out.logPath != "" {
		kv("request log", out.logPath)
	}
	if metricsAddr != "" {
		kv("metrics", "http://"+metricsAddr)
	}
	if t := snap.Config.Telemetry; t.On() {
		kv("telemetry", t.OTLP.Endpoint+" ("+t.OTLP.Protocol+"): "+telemetrySignals(t))
	}
	fmt.Fprintln(a.Out, p.dim("\n  Ctrl-C stops it · in the background: promptgate install · all settings: promptgate setup"))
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
