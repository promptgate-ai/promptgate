// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command mockllm serves the deterministic mock LLM provider used as the
// upstream in latency benchmarks. See bench/README.md for usage.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
)

func parse(args []string) (addr string, opts mockllm.Options, err error) {
	fs := flag.NewFlagSet("mockllm", flag.ContinueOnError)
	opts = mockllm.DefaultOptions()
	fs.StringVar(&addr, "addr", "127.0.0.1:9090", "listen address")
	fs.IntVar(&opts.Chunks, "chunks", opts.Chunks, "content chunks per streamed response")
	fs.DurationVar(&opts.FirstTokenDelay, "ttft", 0, "simulated time to first token")
	fs.DurationVar(&opts.ChunkDelay, "chunk-delay", 0, "delay between streamed chunks")
	err = fs.Parse(args)
	return addr, opts, err
}

// serve runs the mock on ln until ctx is cancelled.
func serve(ctx context.Context, ln net.Listener, opts mockllm.Options) error {
	srv := &http.Server{Handler: mockllm.New(opts), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	addr, opts, err := parse(os.Args[1:])
	if err != nil {
		os.Exit(2)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mockllm:", err)
		os.Exit(1)
	}
	fmt.Printf("mockllm listening on http://%s (chunks=%d ttft=%s)\n", ln.Addr(), opts.Chunks, opts.FirstTokenDelay)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := serve(ctx, ln, opts); err != nil {
		fmt.Fprintln(os.Stderr, "mockllm:", err)
		os.Exit(1)
	}
}
