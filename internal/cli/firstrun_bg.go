// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// firstRunBackground installs the service for the config the first start
// wrote, waits for it to answer and shows, on a clean screen, what the
// foreground overview would: where it runs and how to sign in.
func (a *App) firstRunBackground(path string) error {
	if err := a.installService(path, a.serviceSpecFor(path)); err != nil {
		return fmt.Errorf("%w — the config is written; promptgate install tries again", err)
	}
	l, err := a.load()
	if err != nil {
		return err
	}
	addr := displayAddr(l.cfg.Server.Listen)
	up := healthy("http://"+addr, healthWait)
	fmt.Fprint(a.Out, "\033[H\033[2J")
	a.bannerShown = false
	a.banner()
	p := &prompter{out: a.Out, color: a.color(), fd: -1}
	if up {
		fmt.Fprintf(a.Out, "PromptGate runs in the background on http://%s\n\n", addr)
	} else {
		fmt.Fprintf(a.Out, "PromptGate is installed as a service but doesn't answer on http://%s yet —\n"+
			"promptgate service status shows why.\n\n", addr)
	}
	row := func(label, value string) { fmt.Fprintf(a.Out, "  %-28s %s\n", label, value) }
	fmt.Fprintln(a.Out, p.bold("Point your apps here:"))
	row("OpenAI SDKs, Codex", "OPENAI_BASE_URL=http://"+addr+"/v1")
	row("Anthropic SDKs, Claude Code", "ANTHROPIC_BASE_URL=http://"+addr)

	kv := func(label, value string) { fmt.Fprintf(a.Out, "  %-17s %s\n", label, value) }
	fmt.Fprintln(a.Out)
	kv("guardrails", guardSummary(l.cfg.Guardrails))
	if !l.cfg.UI.On() {
		kv("web UI", p.dim("off — ui.enabled in the config (promptgate config set ui.enabled true)"))
	} else {
		ui := "http://" + displayAddr(l.cfg.UI.Listen) + "/"
		if l.cfg.UI.Mount != "" {
			ui = "http://" + addr + l.cfg.UI.Mount + "/"
		}
		kv("web UI", ui)
		if store, err := a.logPath(l.cfg); err == nil && store != "" {
			file := filepath.Join(filepath.Dir(store), initialPasswordFile)
			if pw, err := os.ReadFile(file); err == nil && up {
				kv("web UI sign-in", "admin / "+strings.TrimSpace(string(pw)))
				fmt.Fprintf(a.Out, "  %-17s first start: shown once (also in %s) — you choose your own password after signing in\n", "", file)
			} else {
				kv("web UI sign-in", "admin, password in "+file)
			}
		}
	}
	fmt.Fprintln(a.Out, p.dim("\n  Starts at login · pause: promptgate pause · stop: promptgate service stop · remove: promptgate uninstall"))
	return nil
}
