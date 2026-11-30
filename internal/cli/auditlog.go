// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// secretDir is where the secret key file lives: next to the config.
func (a *App) secretDir(configPath string) (string, error) {
	if configPath != "" {
		return filepath.Dir(configPath), nil
	}
	file, err := a.Paths.ConfigFile()
	if err != nil {
		return "", err
	}
	return filepath.Dir(file), nil
}

// boxLoader opens the secret key (PROMPTGATE_SECRET_KEY or secret.key)
// when first needed, which creates the key file on a first use.
func (a *App) boxLoader(configPath, what string) func() (*secretbox.Box, error) {
	return func() (*secretbox.Box, error) {
		dir, err := a.secretDir(configPath)
		if err != nil {
			return nil, err
		}
		box, err := secretbox.Load(dir, a.Getenv)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		return box, nil
	}
}

// logSealer is the key for request content in the log: a sub-key of
// the secret key, so it is never the key of OAuth tokens or the audit
// chain.
func (a *App) logSealer(configPath string) (store.Sealer, error) {
	box, err := a.boxLoader(configPath, "request log")()
	if err != nil {
		return nil, err
	}
	return secretbox.New(box.Derive("request log v1"))
}

// openAudit opens the audit trail in the request log at logPath.
func (a *App) openAudit(configPath, logPath string, events *ops.Bus, log *slog.Logger) (*audit.Log, error) {
	l, err := audit.Open(logPath, audit.Options{Box: a.boxLoader(configPath, "audit"), Events: events, Log: log})
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	return l, nil
}

// recordCLI writes a change made with the promptgate command to the
// audit trail as actor "cli". Without a request log there is no trail;
// a failure is reported but doesn't undo the change.
func (a *App) recordCLI(ctx context.Context, cfg *config.Config, action, detail string) {
	if logPath, err := a.logPath(cfg); err == nil && logPath != "" {
		a.recordCLIAt(ctx, logPath, action, detail)
	}
}

// recordCLIAt is recordCLI for the request log at logPath.
func (a *App) recordCLIAt(ctx context.Context, logPath, action, detail string) {
	l, err := a.openAudit(a.configPath, logPath, nil, nil)
	if err == nil {
		defer l.Close()
		err = l.Record(ctx, audit.Entry{Actor: "cli", Action: action, Detail: detail})
	}
	if err != nil {
		fmt.Fprintf(a.Err, "promptgate: warning: the change was made, but the audit trail failed: %v\n", err)
	}
}

// startAudit opens the gateway's audit trail, signs the entries of an
// upgraded database, publishes every new entry (also those promptgate
// commands write) and applies audit.retention daily; nil without a
// request log. stop ends it after the gateways.
func (a *App) startAudit(ctx context.Context, configPath string, out *sinks, live func() *config.Config, log *slog.Logger) (*audit.Log, func(), error) {
	if out.logPath == "" {
		return nil, func() {}, nil
	}
	l, err := a.openAudit(configPath, out.logPath, out.events, log)
	if err != nil {
		return nil, nil, err
	}
	if err := l.Anchor(ctx); err != nil {
		log.Error("audit: signing the entries from before the upgrade failed", "err", err)
	}
	pctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { pruneAudit(pctx, l, live, log) })
	wg.Go(func() { l.Follow(pctx) }) // publishes the CLI's changes too
	return l, func() { cancel(); wg.Wait(); _ = l.Close() }, nil
}

// pruneAudit applies audit.retention once a day until ctx ends.
func pruneAudit(ctx context.Context, l *audit.Log, live func() *config.Config, log *slog.Logger) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if r := live().Audit.Retention.Std(); r > 0 {
			if n, err := l.Prune(ctx, r); err != nil && ctx.Err() == nil {
				log.Error("audit retention failed", "err", err)
			} else if n > 0 {
				log.Info("audit entries past audit.retention deleted", "entries", n)
			}
		}
		t.Reset(24 * time.Hour)
	}
}

// saveKeys writes the keys file and records action on name in the audit
// trail.
func (a *App) saveKeys(kf *keyFile, action, name string) error {
	if err := config.SaveKeysFile(kf.path, kf.keys); err != nil {
		return err
	}
	a.recordCLI(context.Background(), kf.cfg, action, name+" in "+filepath.Base(kf.path))
	return nil
}
