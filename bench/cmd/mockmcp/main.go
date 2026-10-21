// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command mockmcp serves the deterministic MCP server used as the
// upstream in MCP gateway benchmarks. See bench/README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockmcp"
)

func main() {
	fs := flag.NewFlagSet("mockmcp", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:9091", "listen address")
	tools := fs.Int("tools", 20, "tools per server")
	_ = fs.Parse(os.Args[1:])
	srv := &http.Server{Addr: *addr, Handler: mockmcp.New(*tools), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	fmt.Fprintf(os.Stderr, "mockmcp listening on http://%s (any path is a server, %d tools)\n", *addr, *tools)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
