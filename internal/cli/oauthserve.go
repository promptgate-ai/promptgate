// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// openOAuth opens the token store and the secret key and returns the
// manager the gateways and the web UI share; nil with the request log
// off, since tokens live there. live returns the current config.
func (a *App) openOAuth(live func() *config.Config, configPath, logPath string, log *slog.Logger) (*oauth.Manager, func(), error) {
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
	box, err := secretbox.Load(dir, a.Getenv)
	if err != nil {
		return nil, nil, fmt.Errorf("oauth: %w", err)
	}
	st, err := store.OpenOAuth(logPath)
	if err != nil {
		return nil, nil, fmt.Errorf("oauth: %w", err)
	}
	m := oauth.New(oauth.Options{Config: live, Store: st, Box: box, Log: log})
	return m, func() { _ = st.Close() }, nil
}
