// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"
)

// Manager is the slice of a service manager the CLI uses. Production uses
// launchd / systemd / the Windows SCM via kardianos/service; tests a fake.
type Manager interface {
	Install() error
	Uninstall() error
	Start() error
	Stop() error
	Restart() error
	Status() (service.Status, error)
}

// serviceSpec is everything that defines the installed service.
type serviceSpec struct {
	system bool
	config string
	env    map[string]string
}

func (s serviceSpec) kardianos(exe string) *service.Config {
	opts := service.KeyValue{"UserService": !s.system, "RunAtLoad": true, "KeepAlive": true, "LogOutput": true}
	if runtime.GOOS == "darwin" && !s.system {
		if home, err := os.UserHomeDir(); err == nil {
			opts["LogDirectory"] = filepath.Join(home, "Library", "Logs", "promptgate")
		}
	}
	return &service.Config{
		Name: "promptgate", DisplayName: "PromptGate",
		Description: "PromptGate AI gateway (https://promptgate.dev)",
		Executable:  exe, Arguments: []string{"start", "--config", s.config},
		Option: opts, EnvVars: s.env,
	}
}

// program adapts `promptgate start` to the service runtime.
type program struct {
	run    func(context.Context) error
	exit   func(error) // when run ends on its own; nil: print it and exit 1
	cancel context.CancelFunc
	done   chan error
}

func (p *program) Start(service.Service) error {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.done = cancel, make(chan error, 1)
	go func() {
		err := p.run(ctx)
		p.done <- err
		// Ended without a stop request — the port is taken, the config
		// broken: say so and exit, so the service manager sees a failed
		// start and restarts it, instead of a process serving nothing.
		if ctx.Err() == nil {
			if p.exit == nil {
				p.exit = exitFailed
			}
			p.exit(err)
		}
	}()
	return nil
}

func exitFailed(err error) {
	if err == nil {
		err = errors.New("stopped unexpectedly")
	}
	fmt.Fprintln(os.Stderr, "promptgate:", err)
	os.Exit(1)
}

func (p *program) Stop(service.Service) error {
	p.cancel()
	return <-p.done
}

// newManager is replaced in tests.
var newManager = func(spec serviceSpec, exe string) (Manager, error) {
	return service.New(&program{}, spec.kardianos(exe))
}

func newInstallCommand(app *App) *cobra.Command {
	var spec serviceSpec
	var passEnv []string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Run PromptGate as a background service (launchd, systemd, Windows)",
		Long: "install registers and starts a service that runs `promptgate start` with the\n" +
			"current config file. Default: a per-user service (LaunchAgent / systemctl\n" +
			"--user); --system installs system-wide and needs root / administrator.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			app.banner()
			l, err := app.load() // refuse to install a broken config
			if err != nil {
				return err
			}
			spec.env = map[string]string{}
			for _, name := range passEnv {
				if v := app.Getenv(name); v != "" {
					spec.env[name] = v
				}
			}
			return app.installService(l.path, spec)
		},
	}
	cmd.Flags().BoolVar(&spec.system, "system", false, "install system-wide instead of for the current user")
	cmd.Flags().StringSliceVar(&passEnv, "pass-env", nil, "copy these environment variables into the service (stored in its definition)")
	return cmd
}

// installService registers and starts the service for the config at
// configPath.
func (a *App) installService(configPath string, spec serviceSpec) error {
	var err error
	if spec.config, err = filepath.Abs(configPath); err != nil {
		return err
	}
	m, err := a.manager(spec)
	if err != nil {
		return err
	}
	if err := m.Install(); err != nil {
		return fmt.Errorf("install service: %w", err)
	}
	if err := m.Start(); err != nil {
		return fmt.Errorf("start service: %w", err)
	}
	fmt.Fprintf(a.Out, "PromptGate is running as a service (config: %s).\n", spec.config)
	a.warnUnpassedEnv(configPath, spec.env)
	fmt.Fprintln(a.Out, "Manage it with: promptgate service status|stop|start|restart · remove: promptgate uninstall")
	return nil
}

// warnUnpassedEnv lists ${VAR}s the config uses that the service won't see.
func (a *App) warnUnpassedEnv(configPath string, passed map[string]string) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return
	}
	var missing []string
	for _, name := range envRefs(string(raw)) {
		if _, ok := passed[name]; !ok && a.Getenv(name) != "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(a.Out, "Note: services don't inherit your shell environment. The config uses %s;\n"+
			"reinstall with --pass-env %s, or put the values in the config.\n",
			strings.Join(missing, ", "), strings.Join(missing, " --pass-env "))
	}
}

// envRefs returns the distinct ${NAME} references in s, sorted.
func envRefs(s string) []string {
	seen := map[string]bool{}
	for {
		i := strings.Index(s, "${")
		if i < 0 {
			break
		}
		s = s[i+2:]
		end := strings.IndexByte(s, '}')
		if end < 0 {
			break
		}
		name, _, _ := strings.Cut(s[:end], ":-")
		if name != "" {
			seen[name] = true
		}
		s = s[end+1:]
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (a *App) manager(spec serviceSpec) (Manager, error) {
	exe, err := a.executable()
	if err != nil {
		return nil, err
	}
	return newManager(spec, exe)
}

// runAsService runs serve under the OS service manager (required on
// Windows, harmless elsewhere) when the process was not started from a
// terminal.
func (a *App) runAsService(serve func(context.Context) error) (bool, error) {
	if service.Interactive() {
		return false, nil
	}
	s, err := service.New(&program{run: serve}, &service.Config{Name: "promptgate"})
	if err != nil {
		return false, err
	}
	return true, s.Run()
}
