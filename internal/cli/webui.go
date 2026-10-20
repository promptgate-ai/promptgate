// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/ui"
)

// webUI is the web UI, prepared but not yet serving.
type webUI struct {
	url string       // shown in the banner; "" when off
	run func()       // starts serving on its own listener; nil when mounted
	ln  net.Listener // its own listener, closed on an early error
}

// prepareUI builds the UI and binds its listener, or mounts it on the
// gateway's port. gatewayAddr is the gateway's bound address.
func prepareUI(ctx context.Context, c config.UI, srv *server.Server, gatewayAddr string, log *slog.Logger) (*webUI, error) {
	if !c.On() {
		return &webUI{}, nil
	}
	h, err := ui.New(ui.Options{Mount: c.Mount, Log: log})
	if err != nil {
		return nil, fmt.Errorf("web UI: %w", err)
	}
	if c.Mount != "" {
		srv.Mount(c.Mount, h)
		return &webUI{url: "http://" + displayAddr(gatewayAddr) + c.Mount + "/"}, nil
	}
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return nil, fmt.Errorf("ui.listen: %w", err)
	}
	if host, _, _ := net.SplitHostPort(c.Listen); !isLoopback(host) {
		log.Warn("the web UI is reachable beyond localhost — make sure only trusted people can reach this port", "listen", c.Listen)
	}
	return &webUI{
		url: "http://" + displayAddr(ln.Addr().String()) + "/",
		ln:  ln,
		run: func() {
			if err := ui.Serve(ctx, ln, h, log); err != nil {
				log.Error("web UI stopped", "err", err)
			}
		},
	}, nil
}

// close releases the listener when start fails before serving.
func (w *webUI) close() {
	if w.ln != nil {
		_ = w.ln.Close()
	}
}
