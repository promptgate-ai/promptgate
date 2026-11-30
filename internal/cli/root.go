// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package cli implements the promptgate command line.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/paths"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// App carries the process environment into commands. Tests replace every
// field, so no command touches os.* directly.
type App struct {
	Out     io.Writer
	Err     io.Writer
	Getenv  func(string) string
	Paths   paths.Resolver
	Catalog *catalog.Catalog
	// Executable locates the running binary; nil uses os.Executable.
	Executable func() (string, error)
	// In is read by interactive prompts; nil uses os.Stdin.
	In io.Reader
	// Terminal reports whether Out is a terminal; nil checks Out.
	Terminal func() bool
	// ReadSecret reads a line without echo; nil reads In, hidden when it
	// is a terminal.
	ReadSecret func() (string, error)
	// LookPath finds a program on the PATH; nil uses exec.LookPath.
	LookPath func(string) (string, error)

	configPath     string
	flags          config.Overrides
	serviceStarted bool // setup installed and started the service
	inFirstRun     bool // start is running setup before it serves
	bannerShown    bool
}

// NewApp returns an App wired to the real process environment.
func NewApp() *App {
	return &App{
		Out: os.Stdout, Err: os.Stderr, Getenv: os.Getenv,
		Paths: paths.Default(), Catalog: catalog.Builtin(),
	}
}

// NewRootCommand builds the command tree.
func NewRootCommand(app *App) *cobra.Command {
	root := &cobra.Command{
		Use:   "promptgate",
		Short: "The self-hosted AI gateway as a single binary",
		Long: "PromptGate sits between your apps and every AI provider: one endpoint,\n" +
			"your keys, budgets, guardrails and logs — with sub-millisecond overhead.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(app.Out)
	root.SetErr(app.Err)
	// promptgate, promptgate help and --help on any command show the
	// logo above the help (in a terminal only, like every banner).
	help := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		app.banner()
		help(c, args)
	})

	pf := root.PersistentFlags()
	pf.StringVarP(&app.configPath, "config", "c", "", "config file (default: OS config dir, or $"+paths.EnvConfig+")")
	pf.StringVar(&app.flags.Listen, "listen", "", "listen address host:port (default "+config.DefaultListen+")")
	pf.StringVarP(&app.flags.Provider, "provider", "p", "", "default provider, e.g. openai, anthropic, groq (default "+config.DefaultProvider+")")
	pf.StringVar(&app.flags.AuthMode, "auth-mode", "", "auth mode: auto, passthrough or keys (default auto)")

	root.AddCommand(
		newVersionCommand(app),
		newInfoCommand(app),
		newValidateCommand(app),
		newConfigCommand(app),
		newSetupCommand(app),
		newStartCommand(app),
		newConnectCommand(app),
		newDisconnectCommand(app),
		newKeysCommand(app),
		newUICommand(app),
		newEndpointsCommand(app),
		newMCPCommand(app),
		newOAuthCommand(app),
		newAPIsCommand(app),
		newEventsCommand(app),
		newWebhooksCommand(app),
		newAuditCommand(app),
		newEvalCommand(app),
		newReplayCommand(app),
		newAnomaliesCommand(app),
		newListsCommand(app),
		newLogsCommand(app),
		newModelCommand(app),
		newStatsCommand(app),
		newBudgetsCommand(app),
		newUpdateCommand(app),
		newInstallCommand(app),
		newUninstallCommand(app),
		newServiceCommand(app),
		newPauseCommand(app),
		newResumeCommand(app),
		newLicensesCommand(app),
	)
	return root
}

// loaded is the outcome of resolving config + providers for a command.
type loaded struct {
	cfg       *config.Config
	src       config.Source
	providers *catalog.Set
	path      string
}

func (a *App) load() (*loaded, error) {
	path, explicit := a.configPath, a.configPath != ""
	if !explicit {
		p, err := a.Paths.ConfigFile()
		if err != nil {
			return nil, err
		}
		path = p
		explicit = a.Getenv(paths.EnvConfig) != ""
	}
	cfg, src, err := config.Load(config.Options{Path: path, Explicit: explicit, Getenv: a.Getenv, Flags: a.flags})
	if err != nil {
		return nil, err
	}
	set, err := catalog.Resolve(cfg, a.Catalog, a.Getenv)
	if err != nil {
		return nil, err
	}
	return &loaded{cfg: cfg, src: src, providers: set, path: path}, nil
}

// Execute runs the CLI with the given arguments and returns the exit code.
func Execute(app *App, args []string) int {
	app.serviceStarted, app.inFirstRun, app.bannerShown = false, false, false // state of one run
	root := NewRootCommand(app)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		var code exitCode
		if errors.As(err, &code) {
			return int(code) // the command already said why
		}
		_, _ = io.WriteString(app.Err, "promptgate: "+err.Error()+"\n")
		return 1
	}
	return 0
}

// exitCode ends a command with that exit status and no further message,
// for commands whose status carries meaning (model check: 1 found, 2
// unreadable).
type exitCode int

func (c exitCode) Error() string { return fmt.Sprintf("exit status %d", int(c)) }
