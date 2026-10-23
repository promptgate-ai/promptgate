// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// openOAuth opens the token store and the secret key and returns the
// manager the gateways and the web UI share; nil with the request log
// off, since tokens live there. live returns the current config.
func (a *App) openOAuth(live func() *config.Config, configPath, logPath string, log *slog.Logger, events *ops.Bus) (*oauth.Manager, func(), error) {
	if logPath == "" {
		if len(live().OAuth.Connections) > 0 {
			log.Warn("OAuth connections need the request log for their tokens, and logging.store is off")
		}
		return nil, func() {}, nil
	}
	dir := filepath.Dir(configPath)
	if configPath == "" {
		file, err := a.Paths.ConfigFile()
		if err != nil {
			return nil, nil, err
		}
		dir = filepath.Dir(file)
	}
	st, err := store.OpenOAuth(logPath)
	if err != nil {
		return nil, nil, fmt.Errorf("oauth: %w", err)
	}
	m := oauth.New(oauth.Options{Config: live, Store: st, Log: log, Events: events, LoadBox: func() (*secretbox.Box, error) {
		box, err := secretbox.Load(dir, a.Getenv)
		if err != nil {
			return nil, fmt.Errorf("oauth: %w", err)
		}
		return box, nil
	}})
	return m, func() { _ = st.Close() }, nil
}

// cliExtras gives the MCP commands (servers, tools, call) what remote
// servers need: the SSRF settings and, when a server uses OAuth, the
// stored tokens. The returned func closes the token store.
func (a *App) cliExtras(cfg *config.Config) (servers.Extras, func()) {
	uses := false
	for _, s := range cfg.MCP.Servers {
		uses = uses || s.OAuth != ""
	}
	noop := func() {}
	logPath, err := a.logPath(cfg)
	if !uses || err != nil || logPath == "" {
		return serverExtras(cfg, nil), noop
	}
	m, closeFn, err := a.openOAuth(func() *config.Config { return cfg }, a.configPath, logPath, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		return serverExtras(cfg, nil), noop
	}
	return serverExtras(cfg, m), closeFn
}
