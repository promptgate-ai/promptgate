// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/mcp/agentcfg"
)

// pauseFile, in the data directory, records what pause undid, so resume
// restores exactly that.
const pauseFile = "paused.json"

type pauseState struct {
	Agents  []string  `json:"agents"`  // route slugs pause disconnected
	Service bool      `json:"service"` // pause stopped the service
	Since   time.Time `json:"since"`
}

// healthWait is how long resume waits for the gateway to answer.
var healthWait = 10 * time.Second

func newPauseCommand(app *App) *cobra.Command {
	var system bool
	cmd := &cobra.Command{
		Use:   "pause",
		Short: "Send coding agents directly to their providers and stop the service",
		Long: "pause disconnects every agent routed through this gateway first, so none is\n" +
			"left without its model, then stops the background service. promptgate resume\n" +
			"undoes exactly that. Config, keys and the request log stay.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			url, err := app.modelURL()
			if err != nil {
				return err
			}
			app.banner()
			st := pauseState{Since: time.Now().UTC()}
			for _, r := range app.connected(url) {
				if _, err := app.disconnect(r, url); err != nil {
					return err
				}
				st.Agents = append(st.Agents, r.Slug())
				app.done(r.Name + " sends its requests directly again — restart running sessions")
			}
			m, err := app.manager(serviceSpec{system: system})
			if err != nil {
				return err
			}
			if s, err := m.Status(); err == nil && s == service.StatusRunning {
				if err := m.Stop(); err != nil {
					return fmt.Errorf("stop service: %w", err)
				}
				st.Service = true
				app.done("PromptGate service stopped")
			}
			if st.Agents == nil && !st.Service {
				fmt.Fprintln(app.Out, "  Nothing to pause: no agent is routed through PromptGate and no service runs.")
			}
			if healthy(url, time.Second) {
				fmt.Fprintf(app.Out, "  A gateway still answers on %s — stop it with Ctrl-C in its terminal.\n", url)
			}
			if err := app.writePause(st); err != nil {
				return err
			}
			_, err = fmt.Fprintln(app.Out, "\n  Resume with: promptgate resume")
			return err
		},
	}
	cmd.Flags().BoolVar(&system, "system", false, "act on the system-wide service")
	return cmd
}

func newResumeCommand(app *App) *cobra.Command {
	var system bool
	cmd := &cobra.Command{
		Use:   "resume",
		Short: "Start the service again and reconnect the agents pause disconnected",
		Long: "resume starts the background service and, once the gateway answers, routes\n" +
			"the agents pause disconnected through it again. Without a running gateway it\n" +
			"leaves the agents alone, so none points at nothing.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			url, err := app.modelURL()
			if err != nil {
				return err
			}
			app.banner()
			st, err := app.readPause()
			if err != nil {
				return err
			}
			m, err := app.manager(serviceSpec{system: system})
			if err != nil {
				return err
			}
			switch s, err := m.Status(); {
			case errors.Is(err, service.ErrNotInstalled):
				fmt.Fprintln(app.Out, "  No background service is installed (promptgate install).")
			case err == nil && s != service.StatusRunning:
				if err := m.Start(); err != nil {
					return fmt.Errorf("start service: %w", err)
				}
				app.done("PromptGate service started")
			}
			if !healthy(url, healthWait) {
				if len(st.Agents) > 0 {
					fmt.Fprintf(app.Out, "  Nothing answers on %s yet, so the agents stay direct. Start PromptGate\n"+
						"  (promptgate start, or promptgate install) and run promptgate resume again.\n", url)
				}
				return nil
			}
			for _, r := range agentcfg.Routes {
				if !slices.Contains(st.Agents, r.Slug()) {
					continue
				}
				if _, err := app.connect(r, url); err != nil {
					return err
				}
				app.done(r.Name + " sends its requests through PromptGate again — restart running sessions")
			}
			if err := app.clearPause(); err != nil {
				return err
			}
			_, err = fmt.Fprintf(app.Out, "\n  PromptGate runs on %s.\n", url)
			return err
		},
	}
	cmd.Flags().BoolVar(&system, "system", false, "act on the system-wide service")
	return cmd
}

// done prints one finished step.
func (a *App) done(text string) {
	if a.color() {
		fmt.Fprintf(a.Out, "  \033[32m✓\033[0m %s\n", text)
		return
	}
	fmt.Fprintf(a.Out, "  ✓ %s\n", text)
}

// healthy reports whether a gateway answers /healthz on url within wait.
func healthy(url string, wait time.Duration) bool {
	client := &http.Client{Timeout: time.Second}
	for deadline := time.Now().Add(wait); ; {
		if res, err := client.Get(url + "/healthz"); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (a *App) pausePath() (string, error) {
	dir, err := a.Paths.DataDir()
	return filepath.Join(dir, pauseFile), err
}

// writePause keeps agents an earlier pause recorded: pausing twice must
// not forget them.
func (a *App) writePause(st pauseState) error {
	prev, err := a.readPause()
	if err != nil {
		return err
	}
	for _, s := range prev.Agents {
		if !slices.Contains(st.Agents, s) {
			st.Agents = append(st.Agents, s)
		}
	}
	st.Service = st.Service || prev.Service
	path, err := a.pausePath()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return configedit.WriteAtomic(path, raw, 0o600)
}

func (a *App) readPause() (pauseState, error) {
	var st pauseState
	path, err := a.pausePath()
	if err != nil {
		return st, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	} else if err != nil {
		return st, err
	}
	return st, json.Unmarshal(raw, &st)
}

func (a *App) clearPause() error {
	path, err := a.pausePath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
