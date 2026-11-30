// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/ui"
)

// initialPasswordFile holds the first admin password next to the
// database until it is changed — for services, whose banner nobody sees.
const initialPasswordFile = "ui-initial-password"

// webUI is the web UI, prepared but not yet serving.
type webUI struct {
	url      string // shown in the banner; "" when off
	password string // the first admin's password, on the first start only
	pwFile   string
	run      func()       // serves on its own listener; nil when mounted
	ln       net.Listener // its own listener, closed on an early error
	accounts *store.Accounts
	requests *store.Reader
	done     chan struct{} // closed when run returns; nil until started
}

// uiEdit lets the web UI change the config file.
type uiEdit struct {
	Path   string
	Check  func(files config.Overlay) error
	Reload func(context.Context) error
	MCP    ui.MCPPanel
	OAuth  *oauth.Manager
	Audit  *audit.Log   // set whenever the request log is on
	Sealer store.Sealer // opens request content in the log
	// Control runs the control tools (webhooks page); Telemetry reports
	// the OTLP exporter (settings page), nil without telemetry.
	Control   *control.Control
	Telemetry func() map[string]metrics.OTLPCounts
}

// checkConfig loads the config as it would be with files changed — the
// config file, keys file or endpoint files, with environment and flags —
// and builds what start builds, so it refuses exactly what promptgate
// validate would refuse after the change.
func (a *App) checkConfig(path string, files config.Overlay) error {
	clean := make(config.Overlay, len(files))
	for p, raw := range files {
		clean[filepath.Clean(p)] = raw
	}
	cfg, _, err := config.Load(config.Options{Path: path, Explicit: true, Getenv: a.Getenv, Flags: a.flags, Files: clean})
	if err != nil {
		return err
	}
	_, err = a.buildSnapshot(cfg)
	return err
}

// prepareUI opens the UI's accounts, creates the first admin, builds the
// UI and binds its listener or mounts it on the gateway's port.
func prepareUI(ctx context.Context, cfg *config.Config, storePath string, srv *server.Server, gatewayAddr string,
	log *slog.Logger, edit uiEdit) (*webUI, error) {
	c := cfg.UI
	if !c.On() {
		return &webUI{}, nil
	}
	if storePath == "" {
		log.Warn("web UI off: it keeps its users in the request log, and logging.store is off")
		return &webUI{}, nil
	}
	acc, err := store.OpenAccounts(storePath)
	if err != nil {
		return nil, fmt.Errorf("web UI: %w", err)
	}
	w := &webUI{accounts: acc, pwFile: filepath.Join(filepath.Dir(storePath), initialPasswordFile)}
	if w.requests, err = store.OpenReader(storePath); err != nil {
		w.close()
		return nil, fmt.Errorf("web UI: %w", err)
	}
	w.requests.SetSealer(edit.Sealer)
	if w.password, err = ui.EnsureAdmin(ctx, acc, edit.Audit); err != nil {
		w.close()
		return nil, fmt.Errorf("web UI: %w", err)
	}
	if w.password != "" {
		if err := os.WriteFile(w.pwFile, []byte(w.password+"\n"), 0o600); err != nil {
			log.Warn("could not save the first web UI password", "file", w.pwFile, "err", err)
		}
	}
	trusted, _ := clientip.ParsePrefixes(cfg.Server.TrustedProxies) // validated with the config
	h, err := ui.New(ui.Options{
		Mount: c.Mount, Log: log, Accounts: acc, Audit: edit.Audit, Requests: w.requests, Snapshot: srv.Current,
		GatewayURL: "http://" + displayAddr(gatewayAddr), Started: time.Now(), LogPath: storePath, Done: ctx.Done(), SessionTTL: c.SessionTTL.Std(),
		SecureCookies: c.SecureCookies, TrustedProxies: trusted,
		PasswordChanged: func(user string) { forgetInitialPassword(w.pwFile, user) },
		ConfigPath:      edit.Path, CheckConfig: edit.Check, Reload: edit.Reload, MCP: edit.MCP, OAuth: edit.OAuth,
		Control: edit.Control, Telemetry: edit.Telemetry,
		// Resolved per call: middleware (metrics) is added after this.
		Gateway: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { srv.Handler().ServeHTTP(w, r) }),
		Cost:    func(e event.Event) (float64, bool) { return costOf(srv.Current(), e) },
	})
	if err != nil {
		w.close()
		return nil, fmt.Errorf("web UI: %w", err)
	}
	if c.Mount != "" {
		srv.Mount(c.Mount, h)
		w.url = "http://" + displayAddr(gatewayAddr) + c.Mount + "/"
		return w, nil
	}
	if w.ln, err = net.Listen("tcp", c.Listen); err != nil {
		w.close()
		return nil, fmt.Errorf("ui.listen: %w", err)
	}
	if host, _, _ := net.SplitHostPort(c.Listen); !isLoopback(host) && !c.SecureCookies {
		log.Warn("the web UI is reachable beyond localhost over plain HTTP — put it behind HTTPS and set ui.secure_cookies", "listen", c.Listen)
	}
	w.url = "http://" + displayAddr(w.ln.Addr().String()) + "/"
	w.run = func() {
		if err := ui.Serve(ctx, w.ln, h, log); err != nil {
			log.Error("web UI stopped", "err", err)
		}
	}
	return w, nil
}

// start serves the UI on its own listener, if it has one.
func (w *webUI) start() {
	if w.run == nil {
		return
	}
	w.done = make(chan struct{})
	go func() { defer close(w.done); w.run() }()
}

// close stops using the database, after the UI's own server has
// finished; on an early error it also releases the listener.
func (w *webUI) close() {
	if w.done != nil {
		<-w.done
	} else if w.ln != nil {
		_ = w.ln.Close()
	}
	if w.accounts != nil {
		_ = w.accounts.Close()
	}
	if w.requests != nil {
		_ = w.requests.Close()
	}
}

// forgetInitialPassword removes the saved first password once admin has
// chosen their own.
func forgetInitialPassword(file, user string) {
	if user != "admin" {
		return
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Default().Warn("could not remove the first web UI password", "file", file, "err", err)
	}
}
