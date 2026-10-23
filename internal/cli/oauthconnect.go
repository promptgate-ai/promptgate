// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// openURL opens a link in the default browser; tests replace it.
var openURL = func(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	return cmd.Start()
}

func newOAuthConnectCommand(app *App) *cobra.Command {
	var noBrowser bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "connect <name>",
		Short: "Connect an OAuth connection: consent in the browser once",
		Long: "Opens the provider's consent page. The provider sends the browser back\n" +
			"to oauth.redirect_url: a running web UI receives it there (sign in if\n" +
			"asked), otherwise this command listens on that address itself.\n" +
			"Client credentials connections fetch a token right away.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := app.oauthEnv()
			if err != nil {
				return err
			}
			defer e.close()
			name := args[0]
			c, ok := e.cfg.OAuth.Connections[name]
			server, auto := strings.CutPrefix(name, "mcp:")
			if auto {
				sc, found := e.cfg.MCP.Servers[server]
				auto = found && sc.OAuth == config.OAuthAuto
			}
			if !ok && !auto {
				return fmt.Errorf("no OAuth connection %q in oauth.connections, and no MCP server with oauth: auto by that name (mcp:<server>)", name)
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			if ok && c.Resolve().Grant == config.GrantClientCredentials {
				if err := e.m.Refresh(ctx, name); err != nil {
					return err
				}
				app.recordCLI(ctx, e.cfg, "oauth.connected", name)
				return printOne(app, e, ctx, name, "connected")
			}
			redirect := e.cfg.OAuthRedirect()
			link, err := e.m.Begin(ctx, name, oauth.OwnerCLI, redirect)
			if err != nil {
				return err
			}
			srv, listenErr := callbackServer(ctx, e.m, redirect)
			fmt.Fprintf(app.Out, "Open this link to connect %s:\n\n  %s\n\n", name, link)
			if !noBrowser {
				_ = openURL(link)
			}
			start := time.Now()
			if listenErr != nil {
				fmt.Fprintf(app.Out, "Waiting for the callback at %s — the running web UI receives it; sign in there if asked.\n", redirect)
			} else {
				defer srv.Close()
				fmt.Fprintf(app.Out, "Waiting for the callback at %s …\n", redirect)
			}
			if err := waitConnected(ctx, e.store, name, start); err != nil {
				return err
			}
			app.recordCLI(cmd.Context(), e.cfg, "oauth.connected", name)
			return printOne(app, e, cmd.Context(), name, "connected")
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "only print the link")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long to wait for the consent")
	return cmd
}

// callbackServer receives the provider's redirect itself when nothing
// listens at the redirect address and it is on this machine.
func callbackServer(ctx context.Context, m *oauth.Manager, redirect string) (*http.Server, error) {
	u, err := url.Parse(redirect)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("not on this machine")
	}
	ln, err := net.Listen("tcp", u.Host)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+u.Path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		name, err := m.Complete(r.Context(), oauth.Callback{State: q.Get("state"), Code: q.Get("code"),
			Error: q.Get("error"), ErrorDescr: q.Get("error_description")}, oauth.OwnerCLI)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, "Connecting %s failed: %v\n", name, err)
			return
		}
		fmt.Fprintf(w, "%s is connected. You can close this tab.\n", name)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { _ = srv.Serve(ln) }()
	return srv, nil
}

// waitConnected polls the store until the connection has a token
// obtained after start — whoever received the callback.
func waitConnected(ctx context.Context, st *store.OAuthStore, name string, start time.Time) error {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if t, err := st.Token(ctx, name); err == nil && t.State == store.TokenConnected && !t.ObtainedAt.Before(start.Truncate(time.Millisecond)) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("no consent for %s arrived: %w", name, ctx.Err())
		case <-tick.C:
		}
	}
}
